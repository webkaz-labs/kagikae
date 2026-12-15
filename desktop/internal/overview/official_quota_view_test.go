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

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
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
	quota := withCLIDeadlines(&Reading{Source: "local", ObservedAt: testNow, Windows: []Window{
		{ID: "five_hour", Minutes: 300, Used: 38, ResetsAt: testNow.Add(time.Hour)},
	}}, testNow)
	a.Accounts = []Account{
		{Tool: "claude", Name: "main", Active: true, GlobalMode: "shared"},
		{Tool: "claude", Name: "side", GlobalMode: "shared", Usage: quota},
	}
	setFixtureSwitchSelection(a.Accounts, "claude", "main", switchShared)
	a.focusTarget = officialClaudeQuotaActionKey
	view := ui.NewTester(a.View, 450, 600)
	action := a.text("officialClaudeQuotaAction")
	if _, shown := view.Access(action); !shown {
		t.Fatal("a different account's readings hid the default login fallback")
	}
	a.Accounts[0].Usage = quota
	view.Frame()
	if _, shown := view.Access(action); !shown || view.HasText(a.text("claudeQuota")) {
		t.Fatal("a partly observed selected account should offer the check in the existing group heading")
	}
	complete := *quota
	complete.Windows = append(slices.Clone(quota.Windows), Window{ID: "seven_day", Minutes: 10080, Used: 27, ResetsAt: testNow.Add(48 * time.Hour)})
	a.Accounts[0].Usage = &complete
	view.Frame()
	if _, shown := view.Access(action); shown || view.HasText(a.text("claudeQuota")) {
		t.Fatal("the fallback card remained after the selected account's quota arrived")
	}
	if a.focusTarget == officialClaudeQuotaActionKey {
		t.Fatal("focus remained on the removed fallback button")
	}
	complete.ObservedAt = testNow.Add(-time.Hour)
	withCLIDeadlines(&complete, testNow)
	view.Frame()
	if _, shown := view.Access(action); !shown || view.HasText(a.text("claudeQuota")) {
		t.Fatal("stale values should keep the compact check available")
	}
}

func TestOfficialClaudeQuotaRedrawsStaleWindowAtItsReset(t *testing.T) {
	a := testApp()
	check := &officialQuotaCheck{}
	const untilReset = 37 * time.Second
	view := ui.NewTester(func(c *ui.Context) {
		if check.result.ReceivedAt.IsZero() {
			check.result.ReceivedAt = c.Now()
			check.result.Windows = []Window{{
				ID: "seven_day", Minutes: 10080, Used: 71,
				ResetsAt: c.Now().Add(readingFreshness + untilReset),
			}}
		}
		a.officialQuotaResult(c, check, c.Now())
	}, 350, 200)
	view.Frame()
	view.Advance(readingFreshness + untilReset - time.Millisecond)
	stale := ("7d" + a.separator() + "71%" + a.separator()) + a.text("staleCompact")
	if !view.HasText(stale) {
		t.Fatal("weekly percentage became unavailable before its recorded reset")
	}
	view.Advance(time.Millisecond)
	if _, shown := view.AccessByRole(ui.RoleImage, "7d "+a.text("quotaResetElapsed")); !shown || view.HasText(stale) {
		t.Fatal("weekly reset did not schedule a redraw after the reading became stale")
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
	const shortPeriod = 30 * time.Second
	shortReset := testNow.Add(shortPeriod)
	calls := 0
	a.ConfigureOfficialQuota(func(ctx context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		requests <- request
		calls++
		switch calls {
		case 2, 3:
			retry <- ctx
			<-ctx.Done()
			return runner.ReadResult{}, ctx.Err()
		case 4:
			return runner.ReadResult{ExitCode: 1}, runner.OfficialQuotaFailure("claude_quota_login_unavailable")
		}
		report := fmt.Sprintf(`{"schema_version":1,"tool":"claude","received_at":%q,"windows":[{"id":"five_hour","minutes":300,"used_percent":87,"resets_at":%q},{"id":"seven_day","minutes":10080,"used_percent":71}]}`,
			testNow.Format(time.RFC3339), shortReset.Format(time.RFC3339))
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

	local := withCLIDeadlines(&Reading{Source: "local", ObservedAt: testNow, Windows: []Window{{ID: "five_hour", Used: 100, ResetsAt: testNow.Add(2 * time.Hour)}}}, testNow)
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
	const result, weeklyResult = "5h · 87%", "7d · 71%"
	resultCaption := a.text("officialClaudeQuotaResult")
	_, sharedAvailable := view.AccessByRole(ui.RoleDisclosure, a.text("sharedClaudeQuotaCompact"))
	if !view.HasText(resultCaption) || !view.HasText(result) || !view.HasText(weeklyResult) || !view.HasText(a.text("resetUnknown")) ||
		!sharedAvailable || accountDisclosure(t, view, "claude / main").Name != account.Name ||
		a.Accounts[0].Usage != nil || a.sharedClaudeUsage != local || !reflect.DeepEqual(a.limitEvents(testNow), forecast) ||
		!view.Focused(action) {
		t.Fatalf("official reading changed local usage, account, reset, or focus: %q", view.Texts())
	}

	cancel := a.text("officialQuotaCancel")
	cancelRetry := func(tabAway bool) {
		t.Helper()
		view.Key(0, ui.KeyEnter)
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
		if tabAway {
			view.Key(0, ui.KeyTab)
		}
		receiveUpdate(t, updates)()
		view.Frame()
		if provider.Err() != context.Canceled || !view.HasText(result) || view.Focused(action) == tabAway {
			t.Fatalf("cancel failed to stop the child, retain the reading or respect focus (tab away: %t)", tabAway)
		}
	}
	cancelRetry(false)
	cancelRetry(true)
	if err := view.Click(action); err != nil {
		t.Fatal(err)
	}
	cancelButton, found := view.AccessByRole(ui.RoleButton, cancel)
	if !found {
		t.Fatal("cancel control is unavailable during retry")
	}
	x, y := cancelButton.Bounds.X+cancelButton.Bounds.W/2, cancelButton.Bounds.Y+cancelButton.Bounds.H/2
	view.Press(x, y)
	receiveUpdate(t, updates)()
	<-requests
	view.Frame()
	caption, found := view.AccessByRole(ui.RoleStatus, resultCaption)
	received := a.localResetTime(testNow, true)
	if !found || !strings.Contains(caption.Description, received) || !view.HasText(result) || !view.HasText(weeklyResult) ||
		!view.HasText(a.text("officialClaudeQuota:claude_quota_login_unavailable")) {
		t.Fatal("failed retry did not show the error and retain the prior windows and receipt time")
	}
	view.Release(x, y)
	if a.officialQuotaDone != nil {
		t.Fatal("releasing a press on the former cancel control started another request")
	}

	originalNow, start := a.Now, view.Now()
	a.Now = func() time.Time { return testNow.Add(view.Now().Sub(start)) }
	stale := a.separator() + a.text("staleCompact")
	view.Advance(shortPeriod)
	resetLabel := "5h " + a.text("quotaResetElapsed")
	reset, shown := view.AccessByRole(ui.RoleImage, resetLabel)
	if !shown || !strings.Contains(reset.Description, a.exactMinuteTime(shortReset)) ||
		view.HasText(result) || view.HasText(result+stale) || !view.HasText(weeklyResult) || view.HasText(weeklyResult+stale) ||
		!view.HasText(resultCaption) {
		t.Fatal("five-hour reset did not replace its percentage and preserve the current weekly window")
	}
	view.Advance(readingFreshness - shortPeriod)
	caption, found = view.AccessByRole(ui.RoleStatus, resultCaption+stale)
	_, shown = view.AccessByRole(ui.RoleImage, resetLabel)
	if !found || !strings.Contains(caption.Description, received) || !shown || view.HasText(result) || !view.HasText(weeklyResult) ||
		view.HasText(result+stale) || view.HasText(weeklyResult+stale) ||
		!view.HasText(a.text("resetUnknown")) || len(requests) != 0 {
		t.Fatal("stale receipt did not preserve the distinct elapsed and stale windows")
	}
	a.Now = originalNow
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
