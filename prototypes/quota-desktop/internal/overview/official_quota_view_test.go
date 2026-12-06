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

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

func TestOfficialQuotaShowsOnlyExplicitMatchingReading(t *testing.T) {
	for _, tc := range []struct {
		name, account string
		localOnly     bool
		wantResult    bool
	}{
		{"matching", "main", false, true},
		{"other signed-in account", "side", false, false},
		{"local-only", "main", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.Japanese = true
			a.Accounts = a.Accounts[2:4]
			a.Accounts[0].Usage = nil
			for i := range a.Accounts {
				a.Accounts[i].GlobalMode = "shared"
			}
			a.selected = a.Accounts[0].key()
			a.cliIntent, a.live = true, true
			if tc.localOnly {
				a.Collector = &Collector{localOnly: true}
			}
			binary := filepath.Join(t.TempDir(), "kae")
			a.Reader, _ = NewReader(binary, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("explicit supply used the resident reader")
				return runner.ReadResult{}, errRead
			})
			updates := make(chan func(), 2)
			calls := make(chan runner.ReadRequest, 2)
			a.Publish = func(fn func()) { updates <- fn }
			a.ConfigureOfficialQuota(func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				calls <- request
				result := fmt.Sprintf(`{"schema_version":1,"tool":"codex","account":%q,"received_at":%q,"windows":[{"id":"five_hour","minutes":300,"used_percent":87,"resets_at":%q},{"id":"seven_day","minutes":10080,"used_percent":71,"resets_at":%q}]}`,
					tc.account, testNow.Format(time.RFC3339), testNow.Add(30*time.Second).Format(time.RFC3339), testNow.Add(time.Hour).Format(time.RFC3339))
				return runner.ReadResult{Stdout: []byte(result)}, nil
			}, func() bool { return true })
			t.Cleanup(a.Close)
			view := ui.NewTester(a.View, 360, 700)
			start := view.Now()
			a.Now = func() time.Time { return testNow.Add(view.Now().Sub(start)) }
			action := a.text("officialQuotaAction")
			if view.HasText(action) {
				t.Fatal("collapsed account has a provider action")
			}
			if err := view.Click(accountDisclosure(t, view, "codex / main").Name); err != nil {
				t.Fatal(err)
			}
			button, hasAction := view.Access(action)
			if tc.localOnly {
				if hasAction {
					t.Fatal("local-only overview exposed the provider action")
				}
				return
			}
			if !hasAction || button.Description != a.text("officialQuotaHelp") || len(calls) != 0 {
				t.Fatalf("detail action=%t description=%q calls=%d selected=%q open=%t texts=%q",
					hasAction, button.Description, len(calls), a.selected, a.detailOpen, view.Texts())
			}
			scrollToDetailItem(t, a, view, action)
			before := accountDisclosure(t, view, "codex / main")
			if err := view.Click(action); err != nil {
				t.Fatal(err)
			}
			receiveUpdate(t, updates)()
			view.Frame()
			request := <-calls
			if request.Binary != binary || request.Dir != filepath.Dir(binary) ||
				!slices.Equal(request.Args, []string{"quota", "codex", "--json"}) {
				t.Fatal("unexpected official quota request")
			}
			after := accountDisclosure(t, view, "codex / main")
			if before.Name != after.Name {
				t.Fatal("manual reading changed the resident account row")
			}
			text := strings.Join(view.Texts(), " ")
			if tc.wantResult {
				if !slices.Contains(view.Texts(), "5h · 87%") || !strings.Contains(text, a.text("officialQuotaResult")) {
					t.Fatalf("matching official reading missing from %s", text)
				}
				stale := " · " + a.text("staleCompact")
				view.Advance(30 * time.Second)
				if !slices.Contains(view.Texts(), "5h · 87%"+stale) || !slices.Contains(view.Texts(), "7d · 71%") ||
					!view.HasText(a.recordedResetLabel(testNow.Add(30*time.Second))) {
					t.Fatal("reset did not age only its own window")
				}
				view.Advance(readingFreshness - 30*time.Second)
				receipt := a.text("officialQuotaResult") + " · " + a.localResetTime(testNow, true)
				if !slices.Contains(view.Texts(), receipt+stale) ||
					!slices.Contains(view.Texts(), "5h · 87%") || !slices.Contains(view.Texts(), "7d · 71%") ||
					!view.HasText(a.recordedResetLabel(testNow.Add(30*time.Second))) ||
					!view.HasText(a.recordedResetLabel(testNow.Add(time.Hour))) || len(calls) != 0 {
					t.Fatal("reading expiry kept official quota current or started another request")
				}
			} else if strings.Contains(text, "87%") || !view.HasText(a.text("officialQuotaMismatch")) {
				t.Fatal("another account's reading was shown or the mismatch was hidden")
			}
			view.Key(0, ui.KeyEscape)
			if view.HasText("5h · 87%") || a.officialQuotaCheck != nil {
				t.Fatal("collapsed account retained the transient reading")
			}
		})
	}
}

func TestOfficialCodexQuotaIsFallbackForActiveAccount(t *testing.T) {
	for _, tc := range []struct {
		name, account     string
		observedAt, reset time.Time
		shortElapsed      bool
		wantAction        bool
	}{
		{"inactive weekly cap", "side", testNow, testNow.Add(time.Hour), false, false},
		{"inactive without usage", "side", time.Time{}, time.Time{}, false, false},
		{"active weekly cap", "main", testNow, testNow.Add(time.Hour), false, false},
		{"active weekly cap after short reset", "main", testNow, testNow.Add(time.Hour), true, false},
		{"active stale weekly cap", "main", testNow.Add(-readingFreshness), testNow.Add(time.Hour), false, true},
		{"active expired weekly cap", "main", testNow, testNow, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.cliIntent, a.live = true, true
			a.Accounts = []Account{
				{Tool: "codex", Name: "main", Active: true, GlobalMode: "shared"},
				{Tool: "codex", Name: "side", GlobalMode: "shared"},
			}
			for i, row := range a.Accounts {
				if row.Name == tc.account && !tc.observedAt.IsZero() {
					usage := &Reading{Source: "cache", ObservedAt: tc.observedAt, Windows: []Window{
						{ID: "seven_day", Minutes: 10080, Used: 100, ResetsAt: tc.reset},
					}}
					if tc.shortElapsed {
						usage.Windows = append(usage.Windows, Window{ID: "five_hour", Minutes: 300, Used: 50, ResetsAt: testNow})
					}
					a.Accounts[i].Usage = usage
				}
			}
			a.Reader, _ = NewReader(filepath.Join(t.TempDir(), "kae"), runner.ReadCommand)
			a.Publish = func(func()) {}
			a.ConfigureOfficialQuota(func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{}, errRead
			}, func() bool { return true })
			t.Cleanup(a.Close)
			key := "codex/" + tc.account
			a.openDetail(key)
			a.focusTarget = officialQuotaActionKey
			view := ui.NewTester(a.View, 450, 600)
			_, shown := view.Access(a.text("officialQuotaAction"))
			if shown != tc.wantAction {
				t.Errorf("provider action shown=%t, want %t", shown, tc.wantAction)
			}
			if !tc.wantAction {
				a.checkOfficialQuota(key)
				if a.officialQuotaDone != nil || a.focusTarget == officialQuotaActionKey || !a.detailOpen || a.selected != key {
					t.Fatal("hidden action was dispatched, retained focus, or changed the open account")
				}
			}
		})
	}
}

func TestLeavingOverviewCancelsOfficialQuota(t *testing.T) {
	for _, tc := range []struct {
		name  string
		leave func(*App)
	}{
		{"hide", func(a *App) {
			a.focusTarget = officialQuotaCancelKey
			a.HideOverview()
			if a.focusTarget != officialQuotaActionKey {
				t.Error("hidden detail did not restore the quota action focus target")
			}
		}},
		{"settings", (*App).requestAppSettings},
		{"sessions", (*App).requestSessions},
		{"current activity", (*App).requestActivity},
		{"recorded switch", func(a *App) {
			rows := slices.Clone(a.Accounts)
			for i := range rows {
				if rows[i].Tool == "codex" {
					rows[i].GlobalMode, rows[i].IsolatedAccount = "isolated", "side"
				}
			}
			a.replaceOverviewRows(rows)
			a.checkOfficialQuota("codex/main")
			if a.selected != "codex/main" || !a.detailOpen {
				t.Error("recorded switch changed the open detail")
			}
		}},
		{"demo", func(a *App) {
			a.DemoSource = nil
			a.refresh(false)
			if a.officialQuotaAvailable("codex/main") {
				t.Error("demo transition still offered the provider action")
			}
		}},
		{"quit", (*App).Close},
	} {
		t.Run(tc.name, func(t *testing.T) { testLeavingOverviewCancelsOfficialQuota(t, tc.leave) })
	}
}

func TestOfficialQuotaRetryKeepsReadingUntilAccountMismatch(t *testing.T) {
	a := testApp()
	a.cliIntent, a.live = true, true
	a.Accounts[2].GlobalMode, a.Accounts[3].GlobalMode = "shared", "shared"
	a.Accounts[2].Usage = nil
	a.Reader, _ = NewReader(filepath.Join(t.TempDir(), "kae"), runner.ReadCommand)
	updates := make(chan func(), 1)
	a.Publish = func(fn func()) { updates <- fn }
	second := make(chan context.Context, 1)
	drain := make(chan struct{})
	releaseCancel := sync.OnceFunc(func() { close(drain) })
	finishMismatch := make(chan struct{})
	calls := 0
	a.ConfigureOfficialQuota(func(ctx context.Context, _ runner.ReadRequest) (runner.ReadResult, error) {
		calls++
		account := "main"
		switch calls {
		case 2:
			second <- ctx
			<-ctx.Done()
			<-drain
		case 3:
			return runner.ReadResult{}, errRead
		case 4:
			select {
			case <-finishMismatch:
			case <-ctx.Done():
				return runner.ReadResult{}, ctx.Err()
			}
			account = "side"
		}
		report := fmt.Sprintf(`{"schema_version":1,"tool":"codex","account":%q,"received_at":%q,"windows":[{"id":"five_hour","minutes":300,"used_percent":87}]}`, account, testNow.Format(time.RFC3339))
		return runner.ReadResult{Stdout: []byte(report)}, nil
	}, func() bool { return true })
	t.Cleanup(a.Close)
	t.Cleanup(releaseCancel)
	a.openDetail("codex/main")
	a.focusTarget = officialQuotaActionKey
	view := ui.NewTester(a.View, 360, 700)
	click := func(label string) {
		t.Helper()
		if err := view.Click(a.text(label)); err != nil {
			t.Fatal(err)
		}
	}
	resultVisible := func(want bool, status string) {
		t.Helper()
		view.Frame()
		receipt := a.text("officialQuotaResult") + " · " + a.localResetTime(testNow, true)
		if visible := slices.Contains(view.Texts(), "5h · 87%"); visible != want || view.HasText(receipt) != want || status != "" && !view.HasText(a.text(status)) {
			t.Fatalf("result visible=%t (want %t), status=%q, text=%q", visible, want, status, view.Texts())
		}
	}
	click("officialQuotaAction")
	a.Accounts[2].Usage = &Reading{Source: "local", ObservedAt: testNow, Windows: []Window{
		{ID: "seven_day", Used: 100, ResetsAt: testNow.Add(time.Hour)},
	}}
	view.Frame()
	if !view.Focused(a.text("officialQuotaCancel")) {
		t.Fatal("arriving overview data hid the running provider check")
	}
	receiveUpdate(t, updates)()
	resultVisible(true, "")
	if !view.Focused(a.text("officialQuotaAction")) {
		t.Fatal("focus did not return to the quota action after completion")
	}
	view.Key(0, ui.KeyEnter)
	resultVisible(true, "officialQuotaLoading")
	if !view.Focused(a.text("officialQuotaCancel")) {
		t.Fatal("focus did not move to the cancellation action during the check")
	}
	var provider context.Context
	select {
	case provider = <-second:
	case <-time.After(3 * time.Second):
		t.Fatal("official quota retry did not start")
	}
	view.Key(0, ui.KeyEnter)
	view.Key(0, ui.KeyTab)
	releaseCancel()
	receiveUpdate(t, updates)()
	if provider.Err() != context.Canceled {
		t.Fatal("cancel action did not cancel the provider invocation")
	}
	resultVisible(true, "officialQuotaCanceled")
	if view.Focused(a.text("officialQuotaAction")) {
		t.Fatal("completion moved focus back after the user tabbed away during cancellation")
	}
	click("officialQuotaAction")
	receiveUpdate(t, updates)()
	resultVisible(true, "officialQuotaFailed")
	click("officialQuotaAction")
	cancel, ok := view.Access(a.text("officialQuotaCancel"))
	if !ok {
		t.Fatal("cancel control is unavailable during retry")
	}
	x, y := cancel.Bounds.X+cancel.Bounds.W/2, cancel.Bounds.Y+cancel.Bounds.H/2
	view.Press(x, y)
	close(finishMismatch)
	receiveUpdate(t, updates)()
	resultVisible(false, "officialQuotaMismatch")
	view.Release(x, y)
	if a.officialQuotaDone != nil {
		t.Fatal("releasing a press on the former cancel control started another request")
	}
}

func testLeavingOverviewCancelsOfficialQuota(t *testing.T, leave func(*App)) {
	t.Helper()
	a := testApp()
	a.cliIntent, a.live = true, true
	a.Accounts[2].GlobalMode, a.Accounts[3].GlobalMode = "shared", "shared"
	a.Accounts[2].Usage = nil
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
	a.openDetail("codex/main")
	a.checkOfficialQuota("codex/main")
	if a.officialQuotaDone != nil {
		t.Fatal("an action dispatched to a hidden overview started a request")
	}
	presented = true
	a.checkOfficialQuota("codex/main")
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
	a.Accounts = append(a.Accounts, Account{Tool: "codex", Name: "side"})
	a.chooseFilter("")
	a.openDetail("codex/side")
	view.Frame()
	if _, available := view.Access(action); !available || view.HasText(result) || a.officialQuotaFor(officialClaudeQuotaKey) != nil {
		t.Fatal("entering Codex detail hid the Claude action or retained its previous result")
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
