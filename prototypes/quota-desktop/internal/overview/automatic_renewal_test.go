package overview

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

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
			pendingNotified := false
			a.MenuBarQuotaChanged = func() { pendingNotified = a.mutationRunning() }
			if err := panel.Click(action); err != nil {
				t.Fatal(err)
			}
			if a.CanQuit() || !pendingNotified {
				t.Fatal("renewal preference write must reserve the mutation boundary and notify the menu bar")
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
				if !settings.HasText(a.text("automaticRenewalNotRunning")) {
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
			if !settings.HasText(wanted) {
				t.Fatalf("setting did not show %s: %v", wanted, settings.Texts())
			}
			if err := settings.Click(label); err != nil {
				t.Fatal(err)
			}
			assertCall(toggle)
			a.ActivateOverview()
			assertCall("status")
			panel.Frame()
			if panel.HasText(enable) || panel.HasText(decline) {
				t.Fatal("settings change brought consent back")
			}
		})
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
	a.setManagementSection(managementApp)
	if a.automaticRenewal.request != nil || a.automaticRenewalAvailable() {
		t.Fatal("local-only mode enabled automatic renewal controls or I/O")
	}
}
