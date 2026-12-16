package overview

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func TestAutomaticRenewalDecodesPendingBrowserAccounts(t *testing.T) {
	for _, tc := range []struct {
		name, status, accounts string
		claude, ok             bool
	}{
		{"Codex accounts", "enabled", `["main","side"]`, false, true},
		{"Claude accounts", "active", `["main","side"]`, true, true},
		{"invalid account", "active", `["../side"]`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := fmt.Appendf(nil, `{"schema_version":1,"status":%q,"running":true,"pending_browser_accounts":%s}`, tc.status, tc.accounts)
			report, ok := decodeToolAutomaticRenewal(raw, tc.claude)
			if ok != tc.ok || ok && !reflect.DeepEqual(report.pendingBrowserAccounts, []string{"main", "side"}) {
				t.Fatalf("decoded browser handoff = %+v, valid = %v", report, ok)
			}
		})
	}
}

const ordinaryClaudeReloginGenerationJSON = `,"ordinary_relogin_generation":"2026-11-16T08:00:00.123456789Z"`

func TestOrdinaryClaudeReloginReportKeepsBrowserHandoffSeparate(t *testing.T) {
	const base = `{"schema_version":1,"status":"active","running":false,"pending_browser_accounts":["side"]`
	const named = base + `,"ordinary_relogin_account":"main"`
	const raw = named + ordinaryClaudeReloginGenerationJSON + "}"
	for _, tc := range []struct {
		wire       string
		generation time.Time
	}{
		{named + "}", time.Time{}},
		{raw, time.Date(2026, 11, 16, 8, 0, 0, 123456789, time.UTC)},
	} {
		report, ok := decodeToolAutomaticRenewal([]byte(tc.wire), true)
		if !ok || report.ordinaryReloginAccount != "main" || !report.ordinaryReloginGeneration.Equal(tc.generation) ||
			!reflect.DeepEqual(report.pendingBrowserAccounts, []string{"side"}) {
			t.Fatalf("decoded ordinary and managed handoffs: %+v, valid = %v", report, ok)
		}
	}
	for _, invalid := range []string{
		strings.Replace(raw, "main", "../main", 1),
		strings.Replace(raw, "active", "disabled", 1),
		base + ordinaryClaudeReloginGenerationJSON + "}",
		named + `,"ordinary_relogin_generation":"yesterday"}`,
		named + `,"ordinary_relogin_generation":null}`,
	} {
		if _, ok := decodeToolAutomaticRenewal([]byte(invalid), true); ok {
			t.Fatalf("accepted invalid ordinary re-login notice: %s", invalid)
		}
	}
	if _, ok := decodeToolAutomaticRenewal([]byte(raw), false); ok {
		t.Fatal("Codex accepted a Claude-specific re-login notice")
	}
}

// The ordinary reminder's command is copied as the CLI names it, and only
// when it is one of the re-logins that reminder can name; another keeps the
// report and offers no copy.
func TestOrdinaryClaudeReloginCommandDecoding(t *testing.T) {
	const named = `{"schema_version":1,"status":"active","running":false,"ordinary_relogin_account":"main"`
	for _, tc := range []struct {
		command, want string
	}{
		{`["kae","relogin","claude"]`, "kae relogin claude"},
		{`["kae","relogin","claude","main"]`, "kae relogin claude main"},
		{`["kae","relogin","claude","side"]`, ""},
		{`["kae","add","--restore","claude","main"]`, ""},
		{`["sh","-c","kae relogin claude"]`, ""},
	} {
		report, ok := decodeToolAutomaticRenewal([]byte(named+`,"ordinary_relogin_command":`+tc.command+"}"), true)
		if !ok || report.ordinaryReloginAccount != "main" || report.ordinaryReloginCommand != tc.want {
			t.Errorf("%s: %+v (%v), want %q", tc.command, report, ok, tc.want)
		}
	}
	const unnamed = `{"schema_version":1,"status":"active","running":false,"ordinary_relogin_command":["kae","relogin","claude"]}`
	if report, ok := decodeToolAutomaticRenewal([]byte(unnamed), true); !ok || report.ordinaryReloginCommand != "" {
		t.Errorf("a command without its reminder: %+v (%v)", report, ok)
	}
}

const ordinaryClaudeGenerationJSON = `,"ordinary_store_generation":"2026-11-16T08:00:00.123456789Z"`

func TestOrdinaryClaudeStoreDeadlineDecoding(t *testing.T) {
	const date = `,"ordinary_store_deadline":"2026-12-19T12:00:00Z"`
	const main = `,"ordinary_store_account":"main"`
	wantDeadline := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, status, fields, account string
		claude, ok                    bool
	}{
		{"anonymous date", "active", date, "", true, true},
		{"legacy named date", "active", date + main, "", true, true},
		{"named date", "active", date + main + ordinaryClaudeGenerationJSON, "main", true, true},
		{"named without date", "active", main + ordinaryClaudeGenerationJSON, "", true, false},
		{"generation without name", "active", date + ordinaryClaudeGenerationJSON, "", true, false},
		{"invalid generation", "active", date + main + `,"ordinary_store_generation":"yesterday"`, "", true, false},
		{"invalid date", "active", `,"ordinary_store_deadline":"tomorrow"` + main, "", true, false},
		{"inactive", "disabled", date + main, "", true, false},
		{"path name", "active", date + `,"ordinary_store_account":"../main"`, "", true, false},
		{"flag name", "active", date + `,"ordinary_store_account":"--main"`, "", true, false},
		{"empty name", "active", date + `,"ordinary_store_account":""`, "", true, false},
		{"null name", "active", date + `,"ordinary_store_account":null`, "", true, false},
		{"codex", "enabled", date + main, "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := fmt.Appendf(nil, `{"schema_version":1,"status":%q,"running":false%s}`, tc.status, tc.fields)
			report, ok := decodeToolAutomaticRenewal(raw, tc.claude)
			wantGeneration := time.Time{}
			if tc.account != "" {
				wantGeneration = time.Date(2026, 11, 16, 8, 0, 0, 123456789, time.UTC)
			}
			if ok != tc.ok || ok && (report.ordinaryStore.account != tc.account || !report.ordinaryStore.deadline.Equal(wantDeadline) ||
				!report.ordinaryStore.generation.Equal(wantGeneration) || report.ordinaryReloginAccount != "") {
				t.Fatalf("decoded ordinary store report: %+v (%v)", report, ok)
			}
		})
	}
}

func TestRenewalHandoffRefreshOnRefocusWithoutQuotaCollection(t *testing.T) {
	app := testApp()
	app.cliIntent = true
	updates := make(chan func(), 2)
	ordinaryDeadlineRequests := make(chan bool, 3)
	observationRevoked, statusFailed := false, false
	initialDeadline := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	reportedDeadline := initialDeadline
	app.Publish = func(update func()) { updates <- update }
	reader, err := NewReader("/fixture/bin/kae", func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		raw := `{"schema_version":1,"status":"enabled","running":true}`
		if len(request.Args) == 5 && request.Args[3] == "claude" {
			ordinaryDeadlineRequests <- request.IncludeOrdinaryDeadline
			if statusFailed {
				return runner.ReadResult{}, errRead
			}
			raw = `{"schema_version":1,"status":"active","running":true,"pending_browser_accounts":["side"]`
			switch {
			case !observationRevoked && !request.IncludeOrdinaryDeadline:
				raw += `,"ordinary_store_observation_allowed":true`
			case !observationRevoked && !reportedDeadline.IsZero():
				raw += fmt.Sprintf(`,"ordinary_store_deadline":%q,"ordinary_store_account":"main"`, reportedDeadline.Format(time.RFC3339)) + ordinaryClaudeGenerationJSON
			case !request.IncludeOrdinaryDeadline:
				raw += `,"ordinary_store_deadline":"2026-12-20T12:00:00Z"`
			}
			raw += "}"
		}
		return runner.ReadResult{Stdout: []byte(raw)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	app.ConfigureOverview(reader)
	app.ConfigureAutomaticRenewal(func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("refocusing attempted an automatic renewal mutation")
		return runner.ReadResult{}, errRead
	})
	t.Cleanup(app.Close)

	app.refreshAutomaticRenewal()
	if app.automaticRenewal.request != nil || app.claudeRenewal.request != nil {
		t.Fatal("cached data refresh started a renewal read while the tray was hidden")
	}
	app.renewalPresented = true
	app.renewalReadAt = testNow
	app.ActivateOverview()
	if app.automaticRenewal.request != nil || app.claudeRenewal.request != nil {
		t.Fatal("refocusing immediately repeated the status reads")
	}
	app.Now = func() time.Time { return testNow.Add(time.Minute) }
	app.ActivateOverview()
	drainCollection(t, updates, func() bool { return app.automaticRenewal.request == nil && app.claudeRenewal.request == nil })
	if !reflect.DeepEqual(app.claudeRenewal.report.pendingBrowserAccounts, []string{"side"}) ||
		len(app.automaticRenewal.report.pendingBrowserAccounts) != 0 {
		t.Fatal("refocusing did not update the correct provider's pending approval")
	}
	assertProbe := func(want bool) {
		t.Helper()
		select {
		case got := <-ordinaryDeadlineRequests:
			if got != want {
				t.Fatalf("date probe request = %v, want reader opt-in %v", got, want)
			}
		default:
			t.Fatal("missing Claude status request")
		}
	}
	assertEstimate := func(want time.Time) {
		t.Helper()
		estimate := app.claudeRenewal.report.ordinaryStore
		if estimate.account != "main" || !estimate.deadline.Equal(want) ||
			!estimate.generation.Equal(time.Date(2026, 11, 16, 8, 0, 0, 123456789, time.UTC)) {
			t.Fatalf("ordinary estimate = %+v, want %v for the same registration", estimate, want)
		}
	}
	finishRead := func(wantProbe bool) {
		t.Helper()
		drainCollection(t, updates, func() bool { return app.automaticRenewal.request == nil && app.claudeRenewal.request == nil })
		assertProbe(wantProbe)
	}
	finishRead(true)
	assertEstimate(initialDeadline)
	app.setManagementSection(managementSettings)
	finishRead(false)
	assertEstimate(initialDeadline)

	present := func() {
		app.HideOverview()
		app.PresentOverview()
	}
	reportedDeadline = initialDeadline.Add(-24 * time.Hour)
	present()
	assertEstimate(initialDeadline)
	finishRead(true)
	assertEstimate(reportedDeadline)

	assertCleared := func(wantProbe, wantFailed bool) {
		t.Helper()
		finishRead(wantProbe)
		r := &app.claudeRenewal
		if r.report.ordinaryStore != (ordinaryClaudeStoreEstimate{}) || r.failed != wantFailed || r.report.status != "active" {
			t.Fatalf("status left ordinary evidence or changed managed renewal: report=%+v failed=%v", r.report, r.failed)
		}
	}
	observationRevoked = true
	app.setManagementSection(managementSettings)
	assertCleared(false, false)
	observationRevoked = false
	present()
	finishRead(true)
	assertEstimate(reportedDeadline)

	app.Now = func() time.Time { return testNow.Add(2 * time.Minute) }
	app.requestToolAutomaticRenewal(&app.claudeRenewal, "status")
	priorRequest := app.claudeRenewal.request
	var priorPresentationUpdate func()
	select {
	case priorPresentationUpdate = <-updates:
	case <-time.After(3 * time.Second):
		t.Fatal("missing queued status response from prior presentation")
	}
	assertProbe(true)
	previousDeadline := reportedDeadline
	reportedDeadline = time.Time{}
	present()
	if app.claudeRenewal.request == nil || app.claudeRenewal.request == priorRequest {
		t.Fatal("queued status from the prior presentation displaced the new read")
	}
	assertEstimate(previousDeadline)
	assertCleared(true, false)
	priorPresentationUpdate()
	if got := app.ordinaryClaudeStoreDeadline(); !got.IsZero() {
		t.Fatalf("queued status from the prior presentation restored deadline %v", got)
	}
	reportedDeadline = initialDeadline
	present()
	finishRead(true)
	assertEstimate(initialDeadline)
	statusFailed = true
	app.setManagementSection(managementSettings)
	assertCleared(false, true)
	statusFailed = false
	present()
	finishRead(true)
	assertEstimate(initialDeadline)
}

func TestOrdinaryClaudeStoreRevalidatesReplacementInventory(t *testing.T) {
	const raw = `{"schema_version":1,"status":"active","running":false,"ordinary_relogin_account":"main","pending_browser_accounts":["side"],"ordinary_store_deadline":"2026-12-19T12:00:00Z","ordinary_store_account":"main"` +
		ordinaryClaudeGenerationJSON + ordinaryClaudeReloginGenerationJSON + "}"
	generation := quotaRecordTime{Time: time.Date(2026, 11, 16, 8, 0, 0, 123456789, time.UTC)}
	before := []Account{
		{Tool: "claude", Name: "main", GlobalMode: "shared", Active: true, QuotaGeneration: generation},
		{Tool: "claude", Name: "side", GlobalMode: "shared"},
		{Tool: "codex", Name: "main", GlobalMode: "shared", Active: true},
		{Tool: "codex", Name: "side", GlobalMode: "shared"},
	}
	setFixtureSwitchSelection(before, "claude", "main", switchShared)
	setFixtureSwitchSelection(before, "codex", "main", switchShared)
	switchClaude, recapture, switchCodex := slices.Clone(before), slices.Clone(before), slices.Clone(before)
	switchClaude[0].Active, switchClaude[1].Active = false, true
	setFixtureSwitchSelection(switchClaude, "claude", "side", switchShared)
	recapture[0].QuotaGeneration = quotaRecordTime{Time: testNow}
	switchCodex[2].Active, switchCodex[3].Active = false, true
	setFixtureSwitchSelection(switchCodex, "codex", "side", switchShared)
	for _, tc := range []struct {
		name                          string
		rows                          []Account
		initial, switchBack, preserve bool
		legacy                        bool
	}{
		{name: "switch away and back", rows: switchClaude, switchBack: true},
		{name: "same alias recaptured", rows: recapture},
		{name: "Codex switch", rows: switchCodex, preserve: true},
		{name: "first inventory", rows: before, initial: true, preserve: true},
		{name: "first inventory recaptured", rows: recapture, initial: true},
		{name: "legacy reminder", rows: before, initial: true, preserve: true, legacy: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wire := raw
			if tc.legacy {
				wire = strings.Replace(wire, ordinaryClaudeReloginGenerationJSON, "", 1)
			}
			a := testApp()
			t.Cleanup(a.Close)
			a.live = true
			a.Accounts = nil
			if !tc.initial {
				a.Accounts = slices.Clone(before)
			}
			updates := make(chan func(), 1)
			a.Publish = func(update func()) { updates <- update }
			reader, err := NewReader("/fixture/bin/kae", func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				if !request.IncludeOrdinaryDeadline || !slices.Equal(request.Args, []string{"relogin", "--automatic", "status", "claude", "--json"}) {
					t.Errorf("unexpected estimate request: %+v", request)
				}
				return runner.ReadResult{Stdout: []byte(wire)}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			a.ConfigureOverview(reader)
			a.ConfigureAutomaticRenewal(func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("inventory replacement attempted an automatic renewal write")
				return runner.ReadResult{}, errRead
			})
			report, ok := decodeToolAutomaticRenewal([]byte(wire), true)
			if !ok {
				t.Fatal("invalid test status fixture")
			}
			renewal := &a.claudeRenewal
			renewal.report, renewal.ordinaryDeadlineReadAt = report, testNow.Add(-time.Minute)
			a.requestToolAutomaticRenewal(renewal, "status")
			var publish func()
			select {
			case publish = <-updates:
			case <-time.After(3 * time.Second):
				t.Fatal("status result did not reach the UI queue")
			}
			a.replaceOverviewRows(slices.Clone(tc.rows))
			if tc.switchBack {
				a.replaceOverviewRows(slices.Clone(before))
			}
			if !tc.preserve && a.ordinaryClaudeReloginDue(a.Accounts[0]) {
				t.Fatal("account inventory changed but the previous ordinary login still prompted for re-login")
			}
			publish()
			if !slices.Equal(renewal.report.pendingBrowserAccounts, []string{"side"}) {
				t.Fatalf("the independent managed browser handoff changed: %v", renewal.report.pendingBrowserAccounts)
			}
			if want := tc.preserve && !tc.legacy; a.ordinaryClaudeReloginDue(a.Accounts[0]) != want {
				t.Fatalf("ordinary re-login reminder after a queued status result did not match %v", want)
			}
			if tc.initial && !tc.preserve {
				if a.ordinaryClaudeReloginDue(before[0]) || !a.ordinaryClaudeRowDeadline(a.Accounts[0]).IsZero() {
					t.Fatal("old account row or new registration used previous registration evidence")
				}
				if !a.ordinaryClaudeStoreDeadline().Equal(report.ordinaryStore.deadline) {
					t.Fatal("the generic ordinary deadline was lost along with the account binding")
				}
				return
			}
			if tc.preserve {
				if at := a.ordinaryClaudeRowDeadline(a.Accounts[0]); !at.Equal(report.ordinaryStore.deadline) ||
					!renewal.ordinaryDeadlineReadAt.Equal(testNow) {
					t.Fatalf("valid estimate lost after inventory replacement: %v, %v", at, renewal.ordinaryDeadlineReadAt)
				}
			} else if !a.ordinaryClaudeStoreDeadline().IsZero() || !renewal.ordinaryDeadlineReadAt.IsZero() ||
				renewal.report.ordinaryStore != (ordinaryClaudeStoreEstimate{}) {
				t.Fatalf("inventory replacement reused obsolete evidence: %+v, %v", renewal.report.ordinaryStore, renewal.ordinaryDeadlineReadAt)
			}
		})
	}
}

func TestAutomaticRenewalConsentAndSettingsUseSharedCLIChoice(t *testing.T) {
	for _, initial := range []string{"accept", "decline"} {
		t.Run(initial, func(t *testing.T) {
			a := testApp()
			queue := make(chan func(), 8)
			a.Publish = func(fn func()) { queue <- fn }
			a.Manage = func() {}
			calls := make(chan runner.ReadRequest, 8)
			status, running := "pending", false
			fake := func(ctx context.Context, r runner.ReadRequest) (runner.ReadResult, error) {
				if len(r.Args) != 4 || r.Args[0] != "relogin" || r.Args[1] != "--automatic" {
					return runner.ReadResult{}, errRead
				}
				if _, ok := ctx.Deadline(); !ok {
					t.Error("renewal command has no deadline")
				}
				calls <- r
				switch r.Args[2] {
				case "accept":
					status, running = "enabled", false
				case "enable":
					status, running = "enabled", true
				case "decline", "disable":
					status, running = "disabled", false
				}
				return runner.ReadResult{Stdout: fmt.Appendf(nil, `{"schema_version":1,"status":%q,"running":%t}`, status, running)}, nil
			}
			reader, err := NewReader("/fixture/bin/kae", fake)
			if err != nil {
				t.Fatal(err)
			}
			a.ConfigureOverview(reader)
			a.ConfigureAutomaticRenewal(fake)
			t.Cleanup(a.Close)
			assertCall := func(action string) {
				t.Helper()
				select {
				case call := <-calls:
					if !reflect.DeepEqual(call, runner.ReadRequest{Binary: "/fixture/bin/kae", Dir: "/fixture/bin", Args: []string{"relogin", "--automatic", action, "--json"}}) {
						t.Fatalf("unexpected renewal command: %+v", call)
					}
				case <-time.After(3 * time.Second):
					t.Fatalf("missing %s command", action)
				}
				drainCollection(t, queue, func() bool { return a.automaticRenewal.request == nil })
			}
			panel := ui.NewTester(a.View, 450, 500)
			enable, decline := a.text("automaticRenewalEnable"), a.text("automaticRenewalDecline")
			if panel.HasText(enable) || panel.HasText(decline) || a.automaticRenewal.request != nil {
				t.Fatal("opening a render showed consent or queried before overview activation")
			}
			a.ActivateOverview()
			assertCall("status")
			panel.Frame()
			if !panel.HasText(enable) || !panel.HasText(decline) {
				t.Fatalf("pending consent missing or incomplete: %v", panel.Texts())
			}
			action := enable
			if initial == "decline" {
				action = decline
			}
			if err := panel.Click(action); err != nil {
				t.Fatal(err)
			}
			if a.CanQuit() {
				t.Fatal("renewal preference write did not reserve the mutation boundary")
			}
			assertCall(initial)
			panel.Frame()
			if panel.HasText(enable) || panel.HasText(decline) {
				t.Fatal("resolved consent still shown")
			}
			a.requestAppSettings()
			assertCall("status")
			settings := ui.NewTester(a.ManagementView, 820, 650)
			if initial == "accept" {
				if _, ok := settings.AccessByRole(ui.RoleAlert, a.text("automaticRenewalNotRunning")); !ok {
					t.Fatalf("enabled preference did not show the stopped watcher: %v", settings.Texts())
				}
				if err := settings.Click(a.text("automaticRenewalStart")); err != nil {
					t.Fatal(err)
				}
				assertCall("enable")
				settings.Frame()
			}
			toggle, label, wanted := "disable", a.text("automaticRenewalDisable"), a.text("automaticRenewalOn")
			if initial == "decline" {
				toggle, label, wanted = "enable", enable, a.text("automaticRenewalOff")
			}
			if _, ok := settings.AccessByRole(ui.RoleStatus, wanted); !ok {
				t.Fatalf("setting did not show %s: %v", wanted, settings.Texts())
			}
			if err := settings.Click(label); err != nil {
				t.Fatal(err)
			}
			assertCall(toggle)
			a.HideOverview()
			a.ActivateOverview()
			assertCall("status")
			panel.Frame()
			if panel.HasText(enable) || panel.HasText(decline) {
				t.Fatal("settings change brought consent back")
			}
		})
	}
}

func TestClaudeAutomaticRenewalKeepsCodexChoiceIndependent(t *testing.T) {
	a := testApp()
	queue := make(chan func(), 8)
	a.Publish = func(fn func()) { queue <- fn }
	claudeCalls := make(chan string, 8)
	codexCalls := make(chan string, 8)
	status, running := "unconfigured", false
	disables := 0
	fake := func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		if reflect.DeepEqual(req.Args, []string{"ls", "pin", "--json"}) || reflect.DeepEqual(req.Args, []string{"ls", "kae", "--json"}) {
			return runner.ReadResult{}, errRead
		}
		if reflect.DeepEqual(req.Args, []string{"relogin", "--automatic", "status", "--json"}) {
			codexCalls <- "status"
			return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"status":"disabled","running":false}`)}, nil
		}
		if len(req.Args) != 5 || req.Args[0] != "relogin" || req.Args[1] != "--automatic" || req.Args[3] != "claude" || req.Args[4] != "--json" {
			t.Errorf("unexpected command: %v", req.Args)
			return runner.ReadResult{}, errRead
		}
		action := req.Args[2]
		claudeCalls <- action
		switch action {
		case "enable-first-use":
			status, running = "active", false
		case "disable":
			status, running = "disabled", false
			disables++
			if disables == 1 {
				return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"status":"disabled","running":false,"reason":"job_cleanup_failed"}`), ExitCode: 4}, nil
			}
		}
		return runner.ReadResult{Stdout: fmt.Appendf(nil, `{"schema_version":1,"status":%q,"running":%t}`, status, running)}, nil
	}
	reader, err := NewReader("/fixture/bin/kae", fake)
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigureOverview(reader)
	a.ConfigureAutomaticRenewal(fake)
	t.Cleanup(a.Close)
	assertCall := func(want string) {
		t.Helper()
		select {
		case got := <-claudeCalls:
			if got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("missing Claude command %q", want)
		}
		drainCollection(t, queue, func() bool {
			return a.claudeRenewal.request == nil && a.automaticRenewal.request == nil
		})
	}
	assertCodexStatus := func() {
		t.Helper()
		select {
		case <-codexCalls:
		default:
			t.Fatal("missing Codex status call")
		}
	}
	a.ActivateOverview()
	assertCall("status")
	assertCodexStatus()
	panel := ui.NewTester(a.View, 360, 500)
	if !panel.HasText(a.text("claudeRenewalEnable")) || panel.HasText(a.text("automaticRenewalEnable")) {
		t.Fatalf("expected Claude-only consent: %v", panel.Texts())
	}
	if note, ok := panel.AccessByRole(ui.RoleText, a.text("claudeRenewalConsent")); !ok || note.Offscreen ||
		panel.HasText(a.text("automaticRenewalBackground")) {
		t.Fatalf("expected the visible Claude-only consent note at compact width: %v", panel.Texts())
	}
	if err := panel.Click(a.text("claudeRenewalEnable")); err != nil {
		t.Fatal(err)
	}
	assertCall("enable-first-use")
	panel.Frame()
	renewalStatus := a.text("claudeRenewalOverview") + " · " + a.text("claudeRenewalScheduled")
	settingsButton, settingsFound := panel.AccessByRole(ui.RoleButton, a.text("settingsAction"))
	if panel.HasText(renewalStatus) || !settingsFound || !strings.Contains(settingsButton.Description, renewalStatus) ||
		a.automaticRenewal.report.status != "disabled" || panel.HasText(a.text("claudeRenewalEnable")) {
		t.Fatalf("expected scheduled Claude renewal and unchanged Codex consent: %v", panel.Texts())
	}
	a.setManagementSection(managementSettings)
	assertCall("status")
	assertCodexStatus()
	a.managementFocusTarget = "settings-claude-renewal-disable"
	settings := ui.NewTester(a.ManagementView, 820, 650)
	disable := "Claude: Turn off automatic renewal"
	enable := "Claude: Enable automatic renewal"
	retry := "Claude: Retry turning off"
	_, scheduled := settings.AccessByRole(ui.RoleStatus, a.text("claudeRenewalScheduled"))
	_, stopped := settings.AccessByRole(ui.RoleAlert, a.text("automaticRenewalNotRunning"))
	if !scheduled || settings.HasText(a.text("claudeRenewalRegister")) || stopped || !settings.Focused(disable) {
		t.Fatalf("expected focused Claude Disable and no registration recovery for an idle job: %v", settings.Texts())
	}
	if node, ok := settings.AccessByRole(ui.RoleButton, disable); !ok || !node.Focused {
		t.Fatal("focused Settings action did not identify Claude")
	}
	settings.Key(0, ui.KeyEnter)
	if !settings.Focused(a.text("automaticRenewalSaving")) {
		t.Fatal("Claude disable lost keyboard focus while saving")
	}
	assertCall("disable")
	settings.Frame()
	_, off := settings.AccessByRole(ui.RoleStatus, a.text("claudeRenewalOff"))
	_, cleanup := settings.AccessByRole(ui.RoleAlert, a.text("claudeRenewalCleanupPending"))
	if a.claudeRenewal.report.reason != "job_cleanup_failed" || !off || !cleanup || !settings.Focused(retry) {
		t.Fatalf("expected a revoked choice and focused disable retry: %v", settings.Texts())
	}
	a.setManagementSection(managementSettings)
	assertCall("status")
	assertCodexStatus()
	settings.Frame()
	if _, ok := settings.AccessByRole(ui.RoleButton, enable); ok {
		t.Fatal("a status read allowed re-enabling before cleanup")
	}
	a.requestToolAutomaticRenewal(&a.claudeRenewal, "enable")
	if a.claudeRenewal.request != nil {
		t.Fatal("enable dispatched while cleanup was pending")
	}
	a.managementFocusTarget = "settings-claude-renewal-disable"
	settings.Frame()
	settings.Key(0, ui.KeyEnter)
	assertCall("disable")
	settings.Frame()
	if !settings.Focused(enable) || a.automaticRenewal.report.status != "disabled" {
		t.Fatal("cleanup did not restore focus to Claude Enable or changed Codex")
	}
	if node, ok := settings.AccessByRole(ui.RoleButton, enable); !ok || !strings.Contains(node.Description, a.text("claudeRenewalConsent")) {
		t.Fatal("Settings Enable omits the Claude renewal scope and background effect")
	}
	select {
	case <-codexCalls:
		t.Fatal("the Claude action read Codex status")
	default:
	}
}

func TestClaudeAutomaticRenewalColdStatusKeepsCleanupPending(t *testing.T) {
	for _, tc := range []struct {
		name, reason, feedback                    string
		previousCleanup, staleConsent, readFailed bool
	}{
		{"cold cleanup failure", "job_cleanup_failed", "claudeRenewalCleanupPending", false, false, false},
		{"cold missing binding", "job_binding_missing", "claudeRenewalBindingMissing", false, false, false},
		{"cold unverified job", "job_unverified", "claudeRenewalBindingMissing", false, false, false},
		{"new missing binding", "job_binding_missing", "claudeRenewalBindingMissing", true, false, false},
		{"new unverified job", "job_unverified", "claudeRenewalBindingMissing", true, false, false},
		{"stale consent after disable", "job_cleanup_failed", "claudeRenewalCleanupPending", false, true, false},
		{"cleanup with failed status read", "job_cleanup_failed", "automaticRenewalFailed", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			queue := make(chan func(), 4)
			a.Publish = func(fn func()) { queue <- fn }
			reader, err := NewReader("/fixture/bin/kae", func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				switch {
				case reflect.DeepEqual(req.Args, []string{"relogin", "--automatic", "status", "--json"}):
					return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"status":"unsupported","running":false}`)}, nil
				case reflect.DeepEqual(req.Args, []string{"relogin", "--automatic", "status", "claude", "--json"}):
					if tc.readFailed {
						return runner.ReadResult{ExitCode: -1}, errRead
					}
					return runner.ReadResult{Stdout: fmt.Appendf(nil,
						`{"schema_version":1,"status":"disabled","running":false,"reason":%q}`, tc.reason)}, nil
				case reflect.DeepEqual(req.Args, []string{"ls", "pin", "--json"}):
					return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"bindings":[]}`)}, nil
				case reflect.DeepEqual(req.Args, []string{"ls", "kae", "--json"}):
					return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"places":[]}`)}, nil
				default:
					t.Errorf("unexpected CLI command: %v", req.Args)
					return runner.ReadResult{}, errRead
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			a.ConfigureOverview(reader)
			a.ConfigureAutomaticRenewal(func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				if tc.staleConsent && reflect.DeepEqual(req.Args, []string{"relogin", "--automatic", "enable-first-use", "claude", "--json"}) {
					return runner.ReadResult{Stdout: fmt.Appendf(nil,
						`{"schema_version":1,"status":"disabled","running":false,"reason":%q}`, tc.reason)}, nil
				}
				t.Errorf("cold status dispatched an unexpected write: %v", req.Args)
				return runner.ReadResult{}, errRead
			})
			t.Cleanup(a.Close)
			if tc.previousCleanup {
				a.claudeRenewal.report = automaticRenewalReport{status: "disabled", reason: "job_cleanup_failed"}
			}
			if tc.staleConsent {
				a.claudeRenewal.report = automaticRenewalReport{status: "pending"}
				panel := ui.NewTester(a.View, 450, 520)
				if err := panel.Click(a.text("claudeRenewalEnable")); err != nil {
					t.Fatal(err)
				}
				drainCollection(t, queue, func() bool { return a.claudeRenewal.request == nil })
				a.Publish = nil
			}
			a.setManagementSection(managementSettings)
			drainCollection(t, queue, func() bool {
				return a.claudeRenewal.request == nil && a.automaticRenewal.request == nil
			})
			settings := ui.NewTester(a.ManagementView, 820, 650)
			_, feedback := settings.AccessByRole(ui.RoleAlert, a.text(tc.feedback))
			if tc.readFailed {
				if r := a.claudeRenewal; !r.failed || r.report.reason != tc.reason || !feedback {
					t.Fatalf("failed status hid the retry or lost cleanup: %+v, %v", r.report, settings.Texts())
				}
				if _, ok := settings.AccessByRole(ui.RoleButton, "Claude: Check renewal settings"); !ok {
					t.Fatal("status retry is missing")
				}
				return
			}
			_, off := settings.AccessByRole(ui.RoleStatus, a.text("claudeRenewalOff"))
			if r := a.claudeRenewal; r.failed || !off || r.report.reason != tc.reason || !feedback {
				t.Fatalf("expected Claude off with pending cleanup, got %+v and %v", r.report, settings.Texts())
			}
			if _, ok := settings.AccessByRole(ui.RoleButton, "Claude: Retry turning off"); !ok {
				t.Fatal("cleanup retry is missing")
			}
			if _, ok := settings.AccessByRole(ui.RoleButton, "Claude: Enable automatic renewal"); ok {
				t.Fatal("cold status allowed re-enabling before cleanup")
			}
		})
	}
}

func TestClaudeAutomaticRenewalReportDistinguishesSetupAndRegistration(t *testing.T) {
	for _, tc := range []struct{ status, reason, want, feedback, action string }{
		{"unconfigured", "config_missing", "config_missing", "claudeRenewalSetupRequired", ""},
		{"unsupported", "job_not_registered", "job_not_registered", "claudeRenewalNotRegistered", "enable"},
		{"unsupported", "renewal_route_unavailable", "unsupported", "claudeRenewalUnavailable", ""},
		{"unsupported", "job_binding_stale", claudeRenewalBindingStaleStatus, "claudeRenewalStopped", claudeRenewalResume},
	} {
		raw := fmt.Appendf(nil, `{"schema_version":1,"status":%q,"running":false,"reason":%q}`, tc.status, tc.reason)
		report, ok := decodeToolAutomaticRenewal(raw, true)
		if !ok || report.status != tc.want || report.running {
			t.Errorf("Claude reason %s: got %+v, parsed %v", tc.reason, report, ok)
		}
		if _, ok := decodeAutomaticRenewal(raw); ok {
			t.Errorf("accepted a Claude report through the legacy Codex decoder")
		}
		action, _ := claudeRenewalPrimaryAction(&automaticRenewal{report: report})
		if feedback := claudeRenewalStatus(report); feedback != tc.feedback || action != tc.action {
			t.Errorf("Claude reason %s: got feedback %q and action %q", tc.reason, feedback, action)
		}
	}
}

func TestAutomaticRenewalPresentationAndProviderRetries(t *testing.T) {
	a := testApp()
	a.Japanese = true
	a.Manage = func() {}
	queue := make(chan func(), 16)
	a.Publish = func(fn func()) { queue <- fn }
	calls := make(chan string, 8)
	read := func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		switch {
		case reflect.DeepEqual(req.Args, []string{"relogin", "--automatic", "status", "--json"}):
			calls <- "Codex"
			return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"status":"pending","running":false}`)}, nil
		case reflect.DeepEqual(req.Args, []string{"relogin", "--automatic", "status", "claude", "--json"}):
			calls <- "Claude"
			return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"status":"unconfigured","running":false}`)}, nil
		default:
			t.Errorf("unexpected CLI command: %v", req.Args)
			return runner.ReadResult{}, errRead
		}
	}
	noWrite := func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		t.Errorf("presentation or retry dispatched a write: %v", req.Args)
		return runner.ReadResult{}, errRead
	}
	reader, err := NewReader("/fixture/bin/kae", read)
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigureOverview(reader)
	a.ConfigureAutomaticRenewal(noWrite)
	watch := newFakeWatch()
	started := make(chan struct{}, 2)
	collector, err := NewCollector("/fixture/bin/kae", func(string) (runner.WatchProcess, error) {
		started <- struct{}{}
		return watch, nil
	}, noWrite)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ConfigureCollection(collector, CollectionPreferences{Path: filepath.Join(t.TempDir(), "collection.json")}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	a.StartOverview()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("hidden startup did not start the watch")
	}
	if a.automaticRenewal.request != nil || a.claudeRenewal.request != nil {
		t.Fatal("hidden startup requested renewal")
	}
	done := func() bool { return a.automaticRenewal.request == nil && a.claudeRenewal.request == nil }
	assertCalls := func(providers ...string) {
		t.Helper()
		drainCollection(t, queue, done)
		got := make(map[string]int)
		for range providers {
			select {
			case provider := <-calls:
				got[provider]++
			default:
				t.Fatal("missing renewal status read")
			}
		}
		for _, provider := range providers {
			got[provider]--
			if got[provider] != 0 {
				t.Fatalf("unexpected status requests: %v", got)
			}
		}
		select {
		case provider := <-calls:
			t.Fatalf("unexpected extra %s status read", provider)
		default:
		}
	}
	a.PresentOverview()
	assertCalls("Codex", "Claude")
	panel := ui.NewTester(a.View, 360, 500)
	if !panel.HasText(a.text("automaticRenewalBackground")) || panel.HasText(a.text("claudeRenewalConsent")) {
		t.Fatalf("compact overview omitted the background note: %v", panel.Texts())
	}
	for _, tc := range []struct{ name, description string }{
		{"Codex: 自動更新を有効にする", a.text("automaticRenewalScope")},
		{"Claude の更新を有効にする", a.text("claudeRenewalConsent")},
	} {
		if node, ok := panel.AccessByRole(ui.RoleButton, tc.name); !ok || node.Offscreen || !strings.Contains(node.Description, tc.description) {
			t.Fatalf("compact consent action %q is missing, offscreen, or unscoped: %+v", tc.name, node)
		}
	}
	a.PresentOverview()
	assertCalls()
	for _, tc := range []struct {
		provider, focus, label string
		key                    ui.Key
	}{
		{"Codex", "renewal-retry", "Codex: 自動更新の設定を確認", ui.KeyEnter},
		{"Claude", "claude-renewal-retry", "Claude: 自動更新の設定を確認", ui.KeyEnter},
		{"Claude", "claude-renewal-retry", "Claude: 自動更新の設定を確認", ui.KeySpace},
	} {
		a.automaticRenewal.failed = tc.provider == "Codex"
		a.claudeRenewal.failed = tc.provider == "Claude"
		a.focusTarget = tc.focus
		panel.Frame()
		if !panel.Focused(tc.label) {
			t.Fatalf("missing scoped retry focus for %s", tc.provider)
		}
		panel.KeyDown(tc.key)
		if tc.key == ui.KeySpace {
			panel.KeyRepeat(0, tc.key)
			assertCalls()
			panel.KeyUp(tc.key)
		}
		if tc.provider == "Claude" && !panel.Focused(a.text("automaticRenewalReading")) {
			t.Fatal("Claude retry lost focus while reading")
		}
		assertCalls(tc.provider)
		panel.Frame()
		if tc.provider == "Claude" {
			if !panel.Focused(a.text("claudeRenewalEnable")) {
				t.Fatal("retry-to-pending did not focus Claude Enable")
			}
			if tc.key != ui.KeySpace {
				panel.KeyRepeat(0, tc.key)
			}
		}
		if tc.key != ui.KeySpace {
			panel.KeyUp(tc.key)
		}
		if tc.provider == "Claude" && (a.claudeRenewal.request != nil || !panel.Focused(a.text("claudeRenewalEnable"))) {
			t.Fatalf("holding %v after retry activated Claude consent", tc.key)
		}
		assertCalls()
	}
}

func TestAutomaticRenewalCloseCancelsBothBeforeWaiting(t *testing.T) {
	a := testApp()
	a.Publish = func(func()) {}
	canceled := make(chan string, 2)
	releaseCodex := make(chan struct{})
	read := func(ctx context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		<-ctx.Done()
		if len(req.Args) == 4 {
			canceled <- "Codex"
			<-releaseCodex
		} else {
			canceled <- "Claude"
		}
		return runner.ReadResult{}, ctx.Err()
	}
	reader, err := NewReader("/fixture/bin/kae", read)
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigureOverview(reader)
	a.ConfigureAutomaticRenewal(read)
	a.PresentOverview()
	closed := make(chan struct{})
	go func() {
		a.Close()
		close(closed)
	}()
	t.Cleanup(func() {
		close(releaseCodex)
		<-closed
	})
	deadline := time.After(3 * time.Second)
	seen := make(map[string]bool)
	for range 2 {
		select {
		case provider := <-canceled:
			seen[provider] = true
		case <-deadline:
			t.Fatalf("shutdown waited for Codex before canceling both status reads: %v", seen)
		}
	}
	if !seen["Codex"] || !seen["Claude"] {
		t.Fatalf("shutdown did not cancel both status reads: %v", seen)
	}
}

func TestAutomaticRenewalRejectsNonExactReportsAndKeepsLocalModeInert(t *testing.T) {
	for _, raw := range []string{
		`{"schema_version":1,"status":"pending"}`,
		`{"schema_version":1,"status":"pending","running":null}`,
		`{"schema_version":1,"status":"pending","running":false,"status":"enabled"}`,
		`{"schema_version":1,"Status":"pending","running":false}`,
		`{"schema_version":1,"status":"pending","running":false} {}`,
		`{"schema_version":1,"status":"pending","running":false,"diagnostic":"PRIVATE"}`,
		`{"schema_version":2,"status":"pending","running":false}`,
		`{"schema_version":1,"status":"maybe","running":false}`,
	} {
		if _, ok := decodeAutomaticRenewal([]byte(raw)); ok {
			t.Errorf("accepted invalid report %s", raw)
		}
	}

	a := testApp()
	neverRun := func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("renewal CLI called in local-only mode")
		return runner.ReadResult{}, errRead
	}
	reader, err := NewReader("/fixture/bin/kae", neverRun)
	if err != nil {
		t.Fatal(err)
	}
	a.Publish = func(func()) {}
	a.ConfigureOverview(reader)
	a.ConfigureAutomaticRenewal(neverRun)
	a.Collector = &Collector{localOnly: true}
	a.ActivateOverview()
	a.setManagementSection(managementSettings)
	if a.automaticRenewal.request != nil || a.automaticRenewalAvailable() {
		t.Fatal("local-only mode enabled automatic renewal controls or I/O")
	}
}

func TestSettingsRenewalActionAlignment(t *testing.T) {
	for _, size := range []struct {
		width   int
		scale   float32
		stacked bool
	}{{820, 1, false}, {360, 1.5, true}} {
		t.Run(fmt.Sprintf("%d-%.1f", size.width, size.scale), func(t *testing.T) {
			a, calls := managementNavigationFixture(t)
			a.Japanese, a.cliIntent = true, true
			a.Collector = &Collector{}
			a.collectionState = "stopped"
			a.ConfigureAutomaticRenewal(runner.SwitchRun(a.Reader.run))
			a.automaticRenewal.report = automaticRenewalReport{status: "enabled", running: true}
			a.claudeRenewal.report.status = "active"
			a.managementSection = managementSettings
			view := ui.NewTesterWith(a.ManagementView, size.width, 1000, ui.TesterOptions{
				Preferences: ui.Preferences{TextScale: size.scale, ReduceMotion: true},
			})
			var first ui.Rect
			for _, provider := range []string{"Codex", "Claude"} {
				heading, ok := view.AccessByRole(ui.RoleHeading, provider)
				name := fmt.Sprintf(a.text("automaticRenewalActionName"), provider, a.text("automaticRenewalDisable"))
				action, found := view.AccessByRole(ui.RoleButton, name)
				if !ok || !found || action.Offscreen || action.Bounds.X < 0 || action.Bounds.X+action.Bounds.W > float32(size.width) {
					t.Fatalf("unreachable %s setting: heading=%+v action=%+v", provider, heading, action)
				}
				if provider == "Claude" && first.X != action.Bounds.X {
					t.Fatalf("actions start at different positions: Codex=%+v Claude=%+v", first, action.Bounds)
				}
				if size.stacked && action.Bounds.Y < heading.Bounds.Y+heading.Bounds.H {
					t.Fatalf("%s action overlaps its label row at large text: heading=%+v action=%+v", provider, heading.Bounds, action.Bounds)
				}
				first = action.Bounds
			}
			if !size.stacked {
				full := a.text("automaticRenewalOn")
				status, ok := view.AccessByRole(ui.RoleStatus, full)
				_, expanded := view.AccessByRole(ui.RoleTooltip, full)
				if !ok || expanded || view.HasText(a.text("settingsRenewalScope")) {
					t.Fatalf("expected a compact watcher status with accessible detail: %+v", status)
				}
				view.Move(status.Bounds.X+status.Bounds.W/2, status.Bounds.Y+status.Bounds.H/2)
				view.Advance(time.Second)
				if _, shown := view.AccessByRole(ui.RoleTooltip, full); !shown {
					t.Fatal("hovering the watcher status did not reveal its full text")
				}
				for _, key := range []string{"collectionStart", "collectionStop"} {
					if key == "collectionStop" {
						a.collectionEnabled = true
						a.collectionState = "collecting"
						view.Frame()
					}
					button, ok := view.AccessByRole(ui.RoleButton, a.text(key))
					if !ok || button.Bounds.X != first.X {
						t.Fatalf("%s starts outside the action column: %+v, want x=%v", key, button, first.X)
					}
				}
			}
			a.automaticRenewal.failed, a.claudeRenewal.failed = true, true
			view.Frame()
			for _, tc := range []struct {
				provider string
				renewal  *automaticRenewal
			}{{"Claude", &a.claudeRenewal}, {"Codex", &a.automaticRenewal}} {
				name := fmt.Sprintf(a.text("automaticRenewalActionName"), tc.provider, a.text("automaticRenewalRetry"))
				button, ok := view.AccessByRole(ui.RoleButton, name)
				if !ok || button.Disabled || button.Description != name || button.Bounds.W != overviewActionSize || button.Bounds.H != overviewActionSize {
					t.Fatalf("expected a compact, provider-named retry: %+v", button)
				}
				tc.renewal.request = &automaticRenewalRequest{action: "status"}
				view.Frame()
				checking, ok := view.AccessByRole(ui.RoleButton, name)
				tc.renewal.request = nil
				if !ok || !checking.Disabled || checking.Bounds.X != button.Bounds.X || checking.Bounds.W != button.Bounds.W {
					t.Fatalf("%s retry while checking: %+v, before: %+v", tc.provider, checking, button)
				}
				view.Frame()
			}
			if calls.Load() != 0 {
				t.Fatal("rendering Settings issued a request")
			}
		})
	}
}

// Resuming a stopped Claude job runs the CLI's pair, disable then enable. A step
// that fails or leaves the job not disabled stops it, and the screen then adopts
// a fresh status read and says the resume did not complete.
func TestClaudeAutomaticRenewalResumeRunsDisableThenEnable(t *testing.T) {
	const (
		stale    = `{"schema_version":1,"status":"unsupported","running":false,"reason":"job_binding_stale"}`
		disabled = `{"schema_version":1,"status":"disabled","running":false}`
		pending  = `{"schema_version":1,"status":"disabled","running":false,"reason":"job_cleanup_failed"}`
		active   = `{"schema_version":1,"status":"active","running":false}`
	)
	type reply struct {
		out  string
		exit int
	}
	for _, tc := range []struct {
		name                  string
		disable, enable, read reply
		wantCalls             []string
		wantStatus            string
		wantNote, wantFailed  bool
	}{
		{
			"both steps succeed",
			reply{disabled, 0},
			reply{active, 0},
			reply{stale, 0},
			[]string{"disable", "enable"},
			"active", false, false,
		},
		{
			"disable leaves cleanup pending",
			reply{pending, 1},
			reply{active, 0},
			reply{pending, 0},
			[]string{"disable", "status"},
			"disabled", true, false,
		},
		{
			"disable fails",
			reply{"", 1},
			reply{active, 0},
			reply{stale, 0},
			[]string{"disable", "status"},
			claudeRenewalBindingStaleStatus, true, false,
		},
		{
			"disable succeeds and enable fails",
			reply{disabled, 0},
			reply{"", 1},
			reply{disabled, 0},
			[]string{"disable", "enable", "status"},
			"disabled", true, false,
		},
		{
			"enable fails and the status read fails",
			reply{disabled, 0},
			reply{"", 1},
			reply{"", 1},
			[]string{"disable", "enable", "status"},
			claudeRenewalBindingStaleStatus, false, true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			queue := make(chan func(), 4)
			a.Publish = func(fn func()) { queue <- fn }
			var mu sync.Mutex
			var calls []string
			record := func(step string) {
				mu.Lock()
				defer mu.Unlock()
				calls = append(calls, step)
			}
			reader, err := NewReader("/fixture/bin/kae", func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				if len(req.Args) == 5 && req.Args[2] == "status" {
					record("status")
				}
				return runner.ReadResult{Stdout: []byte(tc.read.out), ExitCode: tc.read.exit}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			a.ConfigureOverview(reader)
			a.ConfigureAutomaticRenewal(func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				if len(req.Args) != 5 || req.Args[0] != "relogin" || req.Args[1] != "--automatic" || req.Args[3] != "claude" || req.Args[4] != "--json" {
					t.Errorf("unexpected write: %v", req.Args)
					return runner.ReadResult{}, errRead
				}
				record(req.Args[2])
				step := tc.disable
				if req.Args[2] == "enable" {
					step = tc.enable
				}
				return runner.ReadResult{Stdout: []byte(step.out), ExitCode: step.exit}, nil
			})
			t.Cleanup(a.Close)
			a.claudeRenewal.report, _ = decodeToolAutomaticRenewal([]byte(stale), true)
			a.requestToolAutomaticRenewal(&a.claudeRenewal, claudeRenewalResume)
			if a.claudeRenewal.request == nil {
				t.Fatal("resume was not dispatched for a stopped job")
			}
			drainCollection(t, queue, func() bool { return a.claudeRenewal.request == nil })
			mu.Lock()
			defer mu.Unlock()
			r := a.claudeRenewal
			if !slices.Equal(calls, tc.wantCalls) || r.report.status != tc.wantStatus || r.failed != tc.wantFailed || r.resumeFailed != tc.wantNote {
				t.Fatalf("calls %v, report %+v, failed %v, note %v", calls, r.report, r.failed, r.resumeFailed)
			}
			view := ui.NewTester(func(c *ui.Context) { a.renewalSettings(c, false) }, 820, 900)
			if got := view.HasText(a.text("claudeRenewalResumeFailed")); got != tc.wantNote {
				t.Fatalf("resume note shown = %v, want %v: %v", got, tc.wantNote, view.Texts())
			}
		})
	}
	a := testApp()
	a.claudeRenewal.report = automaticRenewalReport{status: "active"}
	a.requestToolAutomaticRenewal(&a.claudeRenewal, claudeRenewalResume)
	if a.claudeRenewal.request != nil {
		t.Fatal("resume dispatched for a job that is not stopped")
	}
}
