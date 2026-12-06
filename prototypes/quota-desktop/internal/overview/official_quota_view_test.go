package overview

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

func TestLeavingOverviewCancelsOfficialClaudeQuota(t *testing.T) {
	for _, tc := range []struct {
		name  string
		leave func(*App)
	}{
		{"hide", func(a *App) {
			a.focusTarget = officialClaudeQuotaCancelKey
			a.HideOverview()
			if a.focusTarget != officialClaudeQuotaActionKey {
				t.Error("hidden overview did not restore the quota action focus target")
			}
		}},
		{"settings", (*App).requestAppSettings},
		{"sessions", (*App).requestSessions},
		{"current activity", (*App).requestActivity},
		{"demo", func(a *App) {
			a.DemoSource = nil
			a.refresh(false)
			if a.officialClaudeQuotaAvailable() {
				t.Error("demo transition still offered the provider action")
			}
		}},
		{"quit", (*App).Close},
	} {
		t.Run(tc.name, func(t *testing.T) { testLeavingOverviewCancelsOfficialQuota(t, tc.leave) })
	}
}

func testLeavingOverviewCancelsOfficialQuota(t *testing.T, leave func(*App)) {
	t.Helper()
	a := testApp()
	a.cliIntent, a.live = true, true
	a.Reader, _ = NewReader(filepath.Join(t.TempDir(), "kae"), runner.ReadCommand)
	updates := make(chan func(), 2)
	a.Publish = func(fn func()) { updates <- fn }
	entered := make(chan context.Context, 1)
	presented := false
	a.ConfigureOfficialQuota(func(ctx context.Context, _ runner.ReadRequest) (runner.ReadResult, error) {
		entered <- ctx
		<-ctx.Done()
		return runner.ReadResult{}, ctx.Err()
	}, func() bool { return presented })
	t.Cleanup(a.Close)
	a.checkOfficialClaudeQuota()
	if a.officialQuotaDone != nil {
		t.Fatal("an action dispatched to a hidden overview started a request")
	}
	presented = true
	a.checkOfficialClaudeQuota()
	var provider context.Context
	select {
	case provider = <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("official quota worker did not start")
	}
	view := ui.NewTester(a.View, 360, 500)
	view.SetWindowHidden(true)
	if a.officialQuotaCheck == nil {
		t.Fatal("an occluded frame canceled the provider request")
	}
	beforeTransition := func() {
		if provider.Err() == nil || a.officialQuotaCheck != nil {
			t.Error("transition began before canceling the provider action")
		}
	}
	a.Manage, a.OpenActivity, a.CloseActivity = beforeTransition, beforeTransition, beforeTransition
	leave(a)
	receiveUpdate(t, updates)()
	if a.officialQuotaCheck != nil || a.officialQuotaDone != nil {
		t.Fatal("hidden overview retained official quota state")
	}
}

func TestOfficialClaudeQuotaIsFallbackForSelectedAccount(t *testing.T) {
	a := testApp()
	a.cliIntent, a.live = true, true
	a.Reader, _ = NewReader(filepath.Join(t.TempDir(), "kae"), func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{}, errRead
	})
	a.Publish = func(fn func()) { fn() }
	a.ConfigureOfficialQuota(func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("rendering the overview must not start a provider request")
		return runner.ReadResult{}, errRead
	}, func() bool { return true })
	quota := &Reading{Source: "local", ObservedAt: testNow, Windows: []Window{
		{ID: "five_hour", Minutes: 300, Used: 38, ResetsAt: testNow.Add(time.Hour)},
	}}
	a.Accounts = []Account{
		{Tool: "claude", Name: "main", Active: true, GlobalMode: "shared"},
		{Tool: "claude", Name: "side", GlobalMode: "shared", Usage: quota},
	}
	a.focusTarget = officialClaudeQuotaActionKey
	view := ui.NewTester(a.View, 450, 600)
	action := a.text("officialClaudeQuotaAction")
	if _, shown := view.Access(action); !shown {
		t.Fatal("a different account's readings hid the default login fallback")
	}
	a.Accounts[0].Usage = quota
	view.Frame()
	if _, shown := view.Access(action); shown || view.HasText(a.text("claudeQuota")) {
		t.Fatal("the fallback card remained after the selected account's quota arrived")
	}
	if a.focusTarget == officialClaudeQuotaActionKey {
		t.Fatal("focus remained on the removed fallback button")
	}
}

func TestOfficialClaudeQuotaRetainsLocalReadingAndCancelsFromKeyboard(t *testing.T) {
	a := testApp()
	a.cliIntent, a.live = true, true
	a.Accounts = nil
	a.reconcile()
	binary := filepath.Join(t.TempDir(), "kae")
	a.Reader, _ = NewReader(binary, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("explicit quota used the resident reader")
		return runner.ReadResult{}, errRead
	})
	updates := make(chan func(), 2)
	a.Publish = func(fn func()) { updates <- fn }
	requests := make(chan runner.ReadRequest, 2)
	retry := make(chan context.Context, 1)
	calls := 0
	a.ConfigureOfficialQuota(func(ctx context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		requests <- request
		calls++
		if calls == 2 {
			retry <- ctx
			<-ctx.Done()
			return runner.ReadResult{}, ctx.Err()
		}
		report := fmt.Sprintf(`{"schema_version":1,"tool":"claude","received_at":%q,"windows":[{"id":"five_hour","minutes":300,"used_percent":87,"resets_at":%q}]}`,
			testNow.Format(time.RFC3339), testNow.Add(time.Hour).Format(time.RFC3339))
		return runner.ReadResult{Stdout: []byte(report)}, nil
	}, func() bool { return true })
	t.Cleanup(a.Close)
	action := a.text("officialClaudeQuotaAction")
	a.focusTarget = officialClaudeQuotaActionKey
	view := ui.NewTester(a.View, 360, 560)
	view.Frame()
	button, available := view.Access(action)
	if !available || button.Description != a.text("officialClaudeQuotaHelp") || button.Bounds.W > 24 ||
		!view.Focused(action) || a.officialQuotaDone != nil || len(requests) != 0 {
		t.Fatalf("idle icon available=%t, description=%q, focused=%t, texts=%q", available, button.Description, view.Focused(action), view.Texts())
	}

	local := &Reading{Source: "local", ObservedAt: testNow, Windows: []Window{{ID: "five_hour", Used: 100, ResetsAt: testNow.Add(time.Minute)}}}
	a.sharedClaudeUsage = local
	a.Accounts = []Account{{Tool: "claude", Name: "main"}}
	a.chooseFilter("claude")
	view.Frame()
	account := accountDisclosure(t, view, "claude / main")
	forecast := a.limitEvents(testNow)
	view.Key(0, ui.KeyEnter)
	receiveUpdate(t, updates)()
	request := <-requests
	if request.Binary != binary || request.Dir != filepath.Dir(binary) ||
		!slices.Equal(request.Args, []string{"quota", "claude", "--json"}) {
		t.Fatalf("unexpected quota request %+v", request)
	}
	view.Frame()
	const result = "5h · 87%"
	_, sharedAvailable := view.AccessByRole(ui.RoleDisclosure, a.text("sharedClaudeQuotaCompact"))
	if !view.HasText(a.text("officialClaudeQuotaResult")) || !view.HasText(result) ||
		!sharedAvailable || accountDisclosure(t, view, "claude / main").Name != account.Name ||
		a.Accounts[0].Usage != nil || a.sharedClaudeUsage != local || !reflect.DeepEqual(a.limitEvents(testNow), forecast) ||
		!view.Focused(action) {
		t.Fatalf("official reading changed local usage, account, reset, or focus: %q", view.Texts())
	}

	view.Key(0, ui.KeyEnter)
	cancel := a.text("officialQuotaCancel")
	if !view.Focused(cancel) || !view.HasText(result) {
		t.Fatal("retry dropped the reading or did not focus cancel")
	}
	var provider context.Context
	select {
	case provider = <-retry:
	case <-time.After(3 * time.Second):
		t.Fatal("Claude quota retry did not start")
	}
	<-requests
	view.Key(0, ui.KeyEnter)
	receiveUpdate(t, updates)()
	view.Frame()
	if provider.Err() != context.Canceled || !view.Focused(action) || !view.HasText(result) {
		t.Fatal("cancel did not stop the Claude child, retain the reading and restore icon focus")
	}
	caption, found := view.Access(a.text("officialClaudeQuotaResult"))
	if !found || !strings.Contains(caption.Description, a.localResetTime(testNow, true)) {
		t.Fatal("the latest official receipt time is missing from the result description")
	}
	a.Accounts = append(a.Accounts, Account{Tool: "codex", Name: "side", Active: true, GlobalMode: "shared"})
	a.chooseFilter("")
	a.openDetail("codex/side")
	view.Frame()
	if _, available := view.Access(action); !available || view.HasText(result) || a.officialQuotaCheck != nil {
		t.Fatal("entering Codex detail hid the Claude action or retained its previous result")
	}
	if _, shown := view.AccessByRole(ui.RoleButton, "Check signed-in Codex quota"); shown ||
		!view.HasText(a.text("noReading")) || len(requests) != 0 {
		t.Fatal("Codex detail with no reading offered a signed-in quota check")
	}
	a.back()
	a.toggleForecast()
	view.Frame()
	if view.HasText(result) || !view.HasText(a.text("sharedClaudeQuota")) {
		t.Fatal("official Claude result leaked into Outlook or displaced shared reading")
	}
	a.toggleForecast()
	a.Collector = &Collector{localOnly: true}
	view.Frame()
	if _, available := view.Access(action); available {
		t.Fatal("local-only overview exposed the official Claude action")
	}
}
