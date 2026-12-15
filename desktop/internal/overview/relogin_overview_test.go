package overview

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func TestOverviewReloginWarningUsesSelectedLoginScope(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("relogin warning classification invoked the CLI runner")
		return runner.ReadResult{}, nil
	})
	a.Manage = func() {}
	a.Japanese = true
	a.Accounts = []Account{
		{
			Tool: "claude", Name: "main", Active: true, GlobalMode: "shared", Credential: "expiring",
			ReloginBy: testNow.Add(72 * time.Hour), SharedConfigLoginAt: testNow.Add(-time.Hour),
			ReloginWarningStore: reloginWarningManagedLogin,
		},
		{Tool: "claude", Name: "side", GlobalMode: "shared", Credential: "stale", ReloginWarningStore: reloginWarningSavedCredential},
	}
	accounts, warnings := a.reloginOverviewAccounts()
	if len(accounts) != 2 || len(warnings) != 1 || warnings[0].Name != "side" || a.isReloginOverviewCandidate(a.Accounts[0]) {
		t.Fatalf("the selected shared login inherited its saved snapshot warning: accounts=%d warnings=%+v", len(accounts), warnings)
	}
	if a.reloginRowWarns(a.Accounts[0]) || !a.reloginGuideAvailable(a.Accounts[0]) {
		t.Fatal("the selected shared login should keep a neutral re-login action")
	}
	if details := a.credentialDescription(a.Accounts[0]); !strings.Contains(details, a.text("savedAuthDeadline")) ||
		!strings.Contains(details, a.text("claudeSharedLoginDeadlineUnknown")) {
		t.Fatal("the saved estimate and shared login status should stay available in details", details)
	}
	a.Accounts[0].Active, a.Accounts[1].Active = false, true
	if _, warnings := a.reloginOverviewAccounts(); len(warnings) != 1 || warnings[0].Name != "side" || a.reloginRowWarns(a.Accounts[0]) {
		t.Fatal("switching away brought back the managed login's saved-snapshot warning", warnings)
	}
	for i := range a.Accounts {
		a.Accounts[i].GlobalMode, a.Accounts[i].IsolatedAccount = "isolated", "side"
	}
	if a.reloginRowWarns(a.Accounts[0]) {
		t.Fatal("a different account's isolated selection should not affect this managed login")
	}
	for i := range a.Accounts {
		a.Accounts[i].GlobalMode, a.Accounts[i].IsolatedAccount = "isolated", "main"
	}
	if a.reloginRowWarns(a.Accounts[0]) {
		t.Fatal("recorded isolation changed the CLI's managed-login warning decision")
	}
	a.Accounts[0].ReloginWarningStore = reloginWarningSavedCredential
	if _, warnings := a.reloginOverviewAccounts(); len(warnings) != 2 {
		t.Fatal("the saved-credential decision for the isolated selection did not warn", warnings)
	}
	a.Accounts[0].ReloginWarningStore = ""
	row := a.Accounts[0]
	if label, evidence, _ := a.quotaAuthLabel(row); label != "" ||
		a.reloginRowWarns(row) || a.isReloginOverviewCandidate(row) ||
		!strings.Contains(evidence, a.text("savedAuthDeadline")) {
		t.Fatalf("missing warning decision should keep the action neutral and the saved expiry available: %q, %q", label, evidence)
	}
}

func TestReloginOverviewAttributesOrdinaryDeadlineOnlyToCurrentClaudeAccount(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("showing the ordinary deadline invoked the CLI runner")
		return runner.ReadResult{}, nil
	})
	a.Manage = func() {}
	generation := quotaRecordTime{Time: testNow.Add(-time.Hour)}
	a.Accounts = []Account{
		{Tool: "claude", Name: "main", Active: true, GlobalMode: "shared", Credential: "stale", QuotaGeneration: generation, ReloginWarningStore: reloginWarningSavedCredential},
		{Tool: "claude", Name: "side", GlobalMode: "shared", Credential: "ok", ReloginWarningStore: reloginWarningSavedCredential},
	}
	// The Overview row words main by its estimate, so main is no candidate until
	// the estimate stops applying; the list then shows every account.
	a.reloginOverviewOpen, a.reloginOverviewAll = true, true
	a.claudeRenewal.report = automaticRenewalReport{status: "active", ordinaryStore: ordinaryClaudeStoreEstimate{
		account: "main", generation: generation, deadline: time.Date(2026, 12, 19, 12, 0, 0, 0, time.Local),
	}}
	const deadline = "Ordinary login deadline estimate 2026-12-19 12:00"
	const badge = "Ordinary est. 12/19"
	const header = "Claude · " + deadline
	main, side := a.Accounts[0], a.Accounts[1]
	if !a.selectedClaudeGlobalAccount(main) || a.ordinaryClaudeReloginDue(main) || a.reloginApprovalPending(main) {
		t.Fatal("the named estimate changed re-login action eligibility")
	}
	if label, description, dated := a.quotaAuthLabel(main); label != badge || !strings.HasPrefix(description, deadline) || !dated {
		t.Fatalf("the Overview row did not prioritize the estimate: %q, %q, %v", label, description, dated)
	}
	a.claudeRenewal.report.ordinaryReloginAccount = "main"
	a.claudeRenewal.report.ordinaryReloginGeneration = generation
	if label, _, dated := a.quotaAuthLabel(main); label != a.text("reloginAction") || dated {
		t.Fatalf("the estimate masked a verified re-login warning: %q, %v", label, dated)
	}
	a.claudeRenewal.report.ordinaryReloginAccount = ""
	view := ui.NewTester(a.View, 480, 560)
	mainLabel := a.text("reloginGuide") + " · claude / main"
	row, found := view.AccessByRole(ui.RoleButton, mainLabel)
	if !found || !strings.HasPrefix(row.Description, deadline) || !slices.Contains(view.Texts(), deadline) || view.HasText(header) {
		t.Fatalf("the matching row should show the estimate before the saved evidence and omit the header: %v, %q", view.Texts(), row.Description)
	}
	if description := a.credentialDescription(side); strings.Contains(description, deadline) {
		t.Fatalf("the other Claude account showed the estimate: %q", description)
	}
	assertGeneric := func() {
		t.Helper()
		view.Frame()
		if slices.Contains(view.Texts(), deadline) || !view.HasText(header) {
			t.Fatalf("the estimate should only appear as a generic date: %v", view.Texts())
		}
	}
	a.Accounts[0].Active, a.Accounts[1].Active = false, true
	assertGeneric()
	a.Accounts[0].Active, a.Accounts[1].Active = true, false
	a.Accounts[0].QuotaGeneration = quotaRecordTime{Time: testNow}
	assertGeneric()
	a.Accounts[0].QuotaGeneration = generation
	a.claudeRenewal.report.ordinaryStore.account = ""
	assertGeneric()
	a.claudeRenewal.failed = true
	view.Frame()
	if view.HasText(deadline) || view.HasText(header) {
		t.Fatalf("a failed status still showed the date: %v", view.Texts())
	}
}

func TestOverviewReloginSummaryOpensExactAccountWithoutReading(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("relogin summary navigation invoked the CLI runner")
		return runner.ReadResult{}, nil
	})
	a.Japanese = true
	a.Accounts = []Account{
		{Tool: "codex", Name: "main", Credential: "ok"},
		{Tool: "codex", Name: "side", Credential: "expiring", ReloginBy: testNow.Add(time.Hour), ReloginWarningStore: reloginWarningSavedCredential},
		{Tool: "claude", Name: "main", Credential: "stale", ReloginWarningStore: reloginWarningSavedCredential},
		{Tool: "cursor", Name: "main", Credential: "stale"},
	}
	a.chooseFilter("codex")
	a.detailOpen = true
	opened := false
	a.Manage = func() { opened = true }
	a.ReturnOverview = func() { a.RestoreManagementFocus() }

	overview := ui.NewTester(a.View, 360, 560)
	const label = "再ログイン · 失効 1件 · 期限間近 1件"
	const claude = "再ログイン案内 · claude / main"
	key, ok := overview.AccessByRole(ui.RoleDisclosure, label)
	refresh, hasRefresh := overview.AccessByRole(ui.RoleButton, a.text("refreshLive"))
	if !ok || !key.Focusable || key.Offscreen || key.Bounds.W != 34 || key.Bounds.H != 34 ||
		!hasRefresh || key.Bounds.X+key.Bounds.W > refresh.Bounds.X ||
		key.Bounds.Y >= refresh.Bounds.Y+refresh.Bounds.H || refresh.Bounds.Y >= key.Bounds.Y+key.Bounds.H {
		t.Fatal("warning summary should fit beside Refresh as an accessible icon", key, refresh)
	}
	click := func(view *ui.Tester, label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err, view.Texts())
		}
		view.Frame()
	}
	writeTestPNG(t, os.Getenv("KAE_RELOGIN_BULK_RENDER_DIR"), "overview-collapsed-ja", overview.Image())
	a.focusTarget = reloginToggleKey([]Account{a.Accounts[1]})
	overview.Frame()
	overview.Key(0, ui.KeyEnter)
	if overview.HasText("cursor") || a.filter != "codex" {
		t.Fatal("summary must show only eligible accounts without changing the filter", overview.Texts())
	}
	writeTestPNG(t, os.Getenv("KAE_RELOGIN_BULK_RENDER_DIR"), "overview-candidates-ja", overview.Image())
	click(overview, a.text("backToAccounts"))
	if a.reloginOverviewOpen || !a.detailOpen || !overview.Focused(label) {
		t.Fatal("toolbar Back did not close the candidate list and restore the underlying view")
	}
	overview.Key(0, ui.KeyEnter)
	click(overview, claude)
	management := ui.NewTester(a.ManagementView, 360, 600)
	if !opened || a.managementOrigin != reloginGuidePrefix+"claude/main" {
		t.Fatal("summary did not navigate to the selected account")
	}
	click(management, a.text("managementOverview"))
	overview.Frame()
	if !overview.Focused(claude) {
		t.Fatal("returning from the guide did not restore the candidate's focus")
	}

	a.Accounts[2].Credential = "ok"
	overview.Frame()
	const soonOnly = "再ログイン · 期限間近 1件"
	if !overview.Focused(soonOnly) || overview.HasText(claude) {
		t.Fatal("removed candidate did not restore focus to the summary", overview.Texts())
	}
	overview.Key(0, ui.KeyEscape)
	overview.Frame()
	if a.reloginOverviewOpen || !overview.Focused(soonOnly) || a.filter != "codex" {
		t.Fatalf("Escape must return to the prior account list: open %t, target %q, summary focused %t",
			a.reloginOverviewOpen, a.focusTarget, overview.Focused(soonOnly))
	}

	a.Accounts[1].Credential = "ok"
	overview.Frame()
	if overview.HasText(soonOnly) || !overview.Focused(a.text("reloginAction")) {
		t.Fatal("cleared warnings must retain focus on the neutral key", overview.Texts())
	}

	a.Accounts[2].Credential = "stale"
	a.focusTarget = reloginToggleKey([]Account{a.Accounts[2]})
	overview.Frame()
	overview.Key(0, ui.KeyEnter)
	click(overview, claude)
	management.Frame()
	a.Accounts[2].Credential = "ok"
	overview.Frame()
	click(management, a.text("managementOverview"))
	overview.Frame()
	if a.focusTarget != overviewFilterKey+"codex" || !overview.Focused("codex") {
		t.Fatal("cleared cross-filter candidate did not return to the original filter", overview.Texts())
	}

	a.detailOpen = false
	a.Accounts[2].Credential = "stale"
	overview.Frame()
	click(overview, "再ログイン · 失効 1件")
	a.focusTarget = reloginSummaryBackKey
	overview.Frame()
	if !overview.Focused(a.text("backToAccounts")) {
		t.Fatal("candidate-only toolbar Back did not receive focus")
	}
	a.Accounts[2].Credential = "ok"
	overview.Frame()
	if a.focusTarget != overviewFilterKey+"codex" || !overview.Focused("codex") {
		t.Fatal("removing the candidate-only Back control did not restore the filter focus", overview.Texts())
	}
}

func TestOverviewReloginKeyOpensUnknownAccountsWithoutWarning(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("manual relogin navigation invoked the CLI runner")
		return runner.ReadResult{}, nil
	})
	a.Japanese = true
	a.Accounts = []Account{
		{Tool: "claude", Name: "main"},
		{Tool: "codex", Name: "side", Credential: "ok"},
		{Tool: "cursor", Name: "main"},
	}
	a.Manage = func() {}
	a.ReturnOverview = a.RestoreManagementFocus
	view := ui.NewTester(a.View, 360, 560)
	const keyLabel = "再ログイン"
	const accountLabel = "再ログイン案内 · claude / main"
	const codexAccountLabel = "再ログイン案内 · codex / side"
	const folder = "KAE_RELOGIN_BULK_RENDER_DIR"
	tap := func(view *ui.Tester, label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err, view.Texts())
		}
		view.Frame()
	}
	if _, ok := view.AccessByRole(ui.RoleDisclosure, keyLabel); !ok {
		t.Fatal("missing neutral re-login key")
	}
	writeTestPNG(t, os.Getenv(folder), "overview-relogin-key-ja", view.Image())
	tap(view, keyLabel)
	if !view.Focused(accountLabel) {
		t.Fatal("opening with the key did not focus the first account")
	}
	if !view.HasText(a.text("authUnknown")) || !view.HasText(a.text("authOK")) || view.HasText("cursor") {
		t.Fatal("manual re-login list should show registered supported accounts with their known verdicts", view.Texts())
	}
	a.Accounts[1].Credential = ""
	codex := &a.Accounts[1]
	now := a.Now()
	response := &Observation{Delivery: "remote_response", TimeBasis: "client_response", At: now}
	codex.QuotaState, codex.QuotaObservedAt = "sampled", now
	codex.Usage = &Reading{
		Source: "cache", ObservedAt: now, Observation: response,
		Windows: []Window{{ID: "seven_day", Minutes: 10080, Used: 100, ResetsAt: now.Add(time.Hour)}},
	}
	a.collectionState = "collecting"
	claude := &a.Accounts[0]
	claude.GlobalMode, claude.Active = "shared", true
	claude.Credential = "stale"
	claude.SharedConfigLoginAt = now.Add(-26 * time.Hour)
	claude.ReloginWarningStore = reloginWarningManagedLogin
	view.Frame()
	writeTestPNG(t, os.Getenv(folder), "relogin-provider-status-ja", view.Image())
	const wantShared = "共有期限 未確認"
	claudeButton, ok := view.AccessByRole(ui.RoleButton, accountLabel)
	if !ok || !view.HasText(wantShared) || view.HasText(a.text("authStale")) ||
		!strings.Contains(claudeButton.Description, a.text("claudeSharedLoginDeadlineUnknown")) ||
		!strings.Contains(claudeButton.Description, a.text("authStale")) {
		t.Fatal("Claude row should show the unverified shared expiry and describe its separate saved expiry", view.Texts(), claudeButton)
	}
	const quotaConfirmed = "利用枠で認証確認済み"
	row, ok := view.AccessByRole(ui.RoleButton, codexAccountLabel)
	if !view.HasText(quotaConfirmed) || !ok || !strings.HasPrefix(row.Description, a.text("codexManagedLogin")+" · "+a.text("codexLoginUnverified")) ||
		!strings.Contains(row.Description, "保存済み認証: 期限の目安なし") || strings.Contains(row.Description, a.text("authUnknown")) ||
		!strings.Contains(row.Description, a.text("quotaRequestAuthAccepted")) {
		t.Fatal("quota authentication should keep the saved and managed scopes distinct", view.Texts(), row)
	}
	for _, evidence := range []string{"expired", "cache_replay", "local_file", "inventory_conflict"} {
		response.Delivery, response.At = evidence, now
		switch evidence {
		case "expired":
			response.Delivery, response.At = "remote_response", now.Add(-15*time.Minute)
		case "inventory_conflict":
			response.Delivery = "remote_response"
			a.accountInventory.watchConflict = true
		}
		view.Frame()
		if view.HasText(quotaConfirmed) || !view.HasText("共有ログイン · 状態未確認") {
			t.Fatal("quota authentication claimed without a fresh attributable response", evidence, view.Texts())
		}
	}
	a.accountInventory.watchConflict = false
	codex.Usage = nil
	claude.SharedConfigLoginAt, claude.Credential = time.Time{}, ""
	for _, tc := range []struct{ observed, label string }{
		{"", "状態未確認"}, {codexLoginSignedIn, "ログイン済み"}, {codexLoginRequired, "再ログインが必要"},
	} {
		a.Accounts[1].managedLogin = codexLoginObservation{tc.observed, a.Now()}
		view.Frame()
		// The word leads the row and the scope is its detail: the part that
		// equals the word is not repeated.
		if !view.HasText(tc.label) || !view.HasText("共有ログイン") && !view.HasText("共有ログイン · "+tc.label) {
			t.Fatal("missing account-scoped Codex sign-in state", tc.observed, view.Texts())
		}
		if tc.observed == codexLoginSignedIn {
			claudeRow, _ := view.AccessByRole(ui.RoleButton, accountLabel)
			codexRow, ok := view.AccessByRole(ui.RoleButton, codexAccountLabel)
			if !ok || codexRow.Bounds.H != claudeRow.Bounds.H ||
				!strings.HasPrefix(codexRow.Description, a.text("codexManagedLogin")+" · "+tc.label) ||
				!strings.Contains(codexRow.Description, "保存済み認証: 期限の目安なし") {
				t.Fatal("compact Codex status should fit on one row and name its scope in the description", codexRow)
			}
			writeTestPNG(t, os.Getenv(folder), "overview-relogin-codex-signed-in-ja", view.Image())
		}
	}

	tap(view, accountLabel)
	guide := ui.NewTester(a.ManagementView, 360, 620)
	if a.managementOrigin != reloginGuidePrefix+"claude/main" || !guide.HasText(a.text("reloginVerdictMissing")) ||
		!guide.HasText(a.text("reloginCLIHelp")) {
		t.Fatal("the selected account's guide must explain recovery even when the verdict is unknown", guide.Texts())
	}
	tap(guide, a.text("managementOverview"))
	view.Frame()
	if !view.Focused(accountLabel) {
		t.Fatal("return did not restore focus to the chosen account")
	}

	a.Accounts[1].Credential = "stale"
	a.Accounts[1].ReloginWarningStore = reloginWarningSavedCredential
	view.Frame()
	const warning = "再ログイン · 失効 1件"
	if _, stillListed := view.AccessByRole(ui.RoleButton, accountLabel); stillListed || !view.Focused(warning) {
		t.Fatal("new warning did not switch the open list and restore focus to the summary", view.Texts())
	}
	a.Accounts[1].RequestAuthentication = quotaRequestAuthRejected
	rejected := a.text("quotaRowAuthRejected")
	// The word leads the row; the detail line keeps the rest and leaves out the
	// part that equals the word.
	a.Accounts[1].managedLogin = codexLoginObservation{"", a.Now()}
	view.Frame()
	if !view.HasText(a.text("authStale")) || !view.HasText(rejected) {
		t.Fatal("saved warning or quota rejection not visible", view.Texts())
	}
	if node, ok := view.AccessByRole(ui.RoleButton, codexAccountLabel); !ok || !strings.Contains(node.Description, rejected) {
		t.Fatal("Codex account button should describe the quota rejection", node)
	}
	// A server login that is signed in is worded as such, as on the Overview
	// row, so the stale snapshot alone does not make the account a candidate.
	a.Accounts[1].managedLogin = codexLoginObservation{codexLoginSignedIn, a.Now()}
	if a.isReloginOverviewCandidate(a.Accounts[1]) {
		t.Fatal("a signed-in Codex login with a stale snapshot joined the candidates")
	}
}

func TestManagementBatchReloginEntryIsFictionalOnly(t *testing.T) {
	a := New(true)
	a.managementSection = managementAccount
	management := ui.NewTester(a.ManagementView, 450, 680)
	label := a.text("batchReloginDemo")
	if err := management.Click(label); err != nil {
		t.Fatal(err, management.Texts())
	}
	management.Frame()
	if a.managementBatchRelogin == nil || !management.HasText("一括再ログインのデモ") {
		t.Fatal("demo did not open", management.Texts())
	}
	writeTestPNG(t, os.Getenv("KAE_RELOGIN_BULK_RENDER_DIR"), "batch-selection-ja", management.Image())
	management.Key(0, ui.KeyEscape)
	management.Frame()
	if a.managementBatchRelogin != nil || !management.Focused(label) {
		t.Fatal("Escape did not return focus to the batch demo entry")
	}

	a.cliIntent = true
	management.Frame()
	if management.HasText(label) || a.canDemoBatchRelogin() {
		t.Fatal("the fictional demo entry appeared in CLI-connected mode")
	}
}

func TestAccountInventoryRefreshUsesSavedReportDuringWatch(t *testing.T) {
	for _, tc := range []struct {
		name                                                  string
		overview, differentGeneration, missing, late, expired bool
	}{
		{name: "overview-relogin", overview: true},
		{name: "account-tab-new-generation", differentGeneration: true},
		{name: "account-tab-cache-veto", missing: true},
		{name: "account-tab-watch-before-cached-publication", late: true},
		{name: "account-tab-expired-Claude-access", expired: true},
		{name: "account-tab-expired-Claude-access-new-registration", expired: true, differentGeneration: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			now := testNow.Add(time.Minute)
			a.Now = func() time.Time { return now }
			a.Manage = func() {}
			updates := make(chan func(), 2)
			a.Publish = func(fn func()) { updates <- fn }
			root := t.TempDir()
			binary := filepath.Join(root, "kae")
			generation := quotaRecordTime{Time: testNow.Add(-time.Hour)}
			used := 16.0
			reading := withCLIDeadlines(&Reading{Source: "cache", ObservedAt: testNow, Windows: []Window{
				{ID: "five_hour", Used: used, Minutes: 300, ResetsAt: testNow.Add(time.Hour)},
			}}, testNow)
			cachedGeneration := generation
			if tc.differentGeneration {
				cachedGeneration.Time = cachedGeneration.Add(time.Minute)
			}
			cached := struct {
				Schema    int                 `json:"schema_version"`
				Accounts  []Account           `json:"accounts"`
				Isolated  []isolatedSelection `json:"global_isolated"`
				Selection []globalSelection   `json:"global_selection"`
			}{
				Schema: 1,
				Accounts: []Account{{
					Tool: "codex", Name: "main", Active: true, Credential: "ok",
					Usage: reading, QuotaGeneration: cachedGeneration, ReloginWarningStore: reloginWarningSavedCredential,
				}},
				Isolated: []isolatedSelection{},
			}
			if tc.missing {
				cached.Accounts[0].Usage = nil
			}
			if tc.expired {
				cached.Accounts[0].Tool = "claude"
			}
			cached.Selection = []globalSelection{{Tool: cached.Accounts[0].Tool, Mode: "shared", Account: "main"}}
			raw, err := json.Marshal(cached)
			if err != nil {
				t.Fatal(err)
			}
			requests := make(chan runner.ReadRequest, 2)
			reader, err := NewReader(binary, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				requests <- req
				return runner.ReadResult{Stdout: raw}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			a.ConfigureOverview(reader)
			process := &refreshableFakeWatch{fakeWatch: newFakeWatch()}
			a.Collector = &Collector{enabled: true, process: process}
			a.collectionState = "collecting"
			t.Cleanup(a.Close)
			isolated := []isolatedSelection{}
			active := true
			snapshot := quotaSnapshot{
				ObservedAt: testNow, SelectionState: "known", Isolated: &isolated,
				Accounts: []quotaAccount{{
					Tool: "codex", Name: "main", Active: &active, Credential: "stale", Usage: reading,
					State: "sampled", QuotaGeneration: generation, Forecasts: []Forecast{{ID: "five_hour", Minutes: 300, State: "flat"}},
					ReloginWarningStore: reloginWarningSavedCredential,
				}},
			}
			if tc.expired {
				watch := &snapshot.Accounts[0]
				watch.Tool, watch.State, watch.UnavailableReason = "claude", "unavailable", quotaSavedAccessExpired
				watch.Forecasts = nil
			}
			snapshot.Selection = &cached.Selection
			a.applyQuota(snapshot)
			if tc.overview {
				view := ui.NewTester(a.View, 360, 560)
				label := a.text("reloginAction") + " · " + fmt.Sprintf(a.text("reloginSummaryExpired"), 1)
				if err := view.Click(label); err != nil {
					t.Fatal(err, view.Texts())
				}
				view.Frame()
				if !a.reloginOverviewOpen || !view.HasText(a.text("readingManagement")) {
					t.Fatal("relogin did not retain the candidate list during the read", view.Texts())
				}
			} else {
				a.requestManagement(managementAccount)
				view := ui.NewTester(a.ManagementView, 820, 650)
				view.Key(ui.Cmd, ui.KeyR)
				if !view.HasText(a.text("readingManagement")) {
					t.Fatal("account tab did not start its cached inventory read", view.Texts())
				}
			}
			complete := receiveUpdate(t, updates)
			req := <-requests
			if req.Binary != binary || req.Dir != root || !slices.Equal(req.Args, []string{"ls", "account", "--cached-only", "--json"}) {
				t.Fatalf("account refresh invoked %+v", req)
			}
			if tc.late {
				snapshot.ObservedAt = testNow.Add(time.Second)
				snapshot.Phase = "complete"
				snapshot.Accounts[0].Credential = "expiring"
				snapshot.Accounts[0].ManagedLogin = codexLoginSignedIn
				a.applyQuota(snapshot)
			}
			complete()
			row := a.Accounts[0]
			wantCredential, wantForecasts, wantQuotaTime := "ok", 1, testNow
			wantReason := ""
			// The saved login differs from the watch row, so the listing row is
			// held for the watch's next snapshot instead of keeping the watch quota.
			held := !tc.late
			if held {
				wantForecasts, wantQuotaTime = 0, time.Time{}
			}
			if got := a.awaitingWatchQuota(row); got != held || process.refreshes != map[bool]int{true: 1}[held] {
				t.Fatalf("held=%v with %d watch refreshes, want held=%v", got, process.refreshes, held)
			}
			if tc.late {
				wantCredential, wantQuotaTime = "expiring", snapshot.ObservedAt
				if !a.accountInventory.revalidate {
					t.Fatal("conflicting cached result did not queue a fresh inventory read")
				}
				if row.managedLogin.stateAt(now) != "" {
					t.Fatal("a conflicting inventory result left an unconfirmed login visible")
				}
			}
			if tc.differentGeneration || tc.missing {
				wantForecasts, wantQuotaTime = 0, time.Time{}
			}
			if tc.missing && row.Usage != nil {
				t.Fatal("watch quota escaped the cache projection's absence")
			}
			if row.UnavailableReason != wantReason {
				t.Fatalf("account refresh reason=%q, want %q", row.UnavailableReason, wantReason)
			}
			if row.Credential != wantCredential || len(row.Forecasts) != wantForecasts || row.QuotaObservedAt != wantQuotaTime || len(requests) != 0 {
				t.Fatalf("account refresh produced credential %q, %d forecasts at %v, %d extra requests", row.Credential, len(row.Forecasts), row.QuotaObservedAt, len(requests))
			}
			if tc.late {
				a.applyQuota(snapshot)
				if a.Accounts[0].managedLogin.stateAt(now) != "" {
					t.Fatal("a watch report restored login state during conflicting inventory")
				}
				now = now.Add(managementRevalidationInterval)
				ui.NewTester(a.View, 450, 600)
				receiveUpdate(t, updates)()
				if req := <-requests; !slices.Equal(req.Args, []string{"ls", "account", "--cached-only", "--json"}) || a.Accounts[0].Credential != "ok" {
					t.Fatal("fresh confirmation did not resolve the intervening watch", req, a.Accounts)
				}
			}
		})
	}
}

func TestAccountInventoryConflictingWatchRequiresCachedConfirmation(t *testing.T) {
	a := testApp()
	now := testNow
	a.Now = func() time.Time { return now }
	updates := make(chan func(), 4)
	a.Publish = func(fn func()) { updates <- fn }
	requests := make(chan runner.ReadRequest, 4)
	replies := make(chan []byte, 4)
	reader, err := NewReader(filepath.Join(t.TempDir(), "kae"), func(ctx context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		requests <- req
		select {
		case raw := <-replies:
			return runner.ReadResult{Stdout: raw}, nil
		case <-ctx.Done():
			return runner.ReadResult{}, ctx.Err()
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigureOverview(reader)
	t.Cleanup(a.Close)
	a.Collector, a.collectionState = &Collector{}, "collecting"
	register := quotaRecordTime{Time: testNow.Add(-time.Hour)}
	active := true
	isolated := []isolatedSelection{}
	latest := quotaSnapshot{ObservedAt: now, SelectionState: "known", Isolated: &isolated, Selection: &[]globalSelection{
		{Tool: "codex", Mode: "shared", Account: "main"},
		{Tool: "claude", Mode: "shared", Account: "main"},
	}, Accounts: []quotaAccount{
		{Tool: "codex", Name: "main", Active: &active, Credential: "stale", QuotaGeneration: register},
		{Tool: "claude", Name: "main", Active: &active, Credential: "ok", QuotaGeneration: register},
	}}
	a.applyQuota(latest)
	cached := func(selected, codex string) []byte {
		return fmt.Appendf(nil, `{"schema_version":1,"global_isolated":[],"global_selection":[{"tool":"codex","mode":"shared","account":%q},{"tool":"claude","mode":"shared","account":"main"}],"accounts":[%s,{"tool":"claude","account":"main","active":true,"credential":"ok","quota_generation":%q}]}`, selected, codex, register.Format(time.RFC3339))
	}
	old := cached("main", fmt.Sprintf(`{"tool":"codex","account":"main","active":true,"credential":"stale","quota_generation":%q}`, register.Format(time.RFC3339)))
	current := cached("side", fmt.Sprintf(`{"tool":"codex","account":"main","active":false,"credential":"ok","quota_generation":%q},{"tool":"codex","account":"side","active":true,"credential":"ok","quota_generation":%q}`, register.Format(time.RFC3339), register.Format(time.RFC3339)))
	awaitRead := func() {
		t.Helper()
		select {
		case req := <-requests:
			if !slices.Equal(req.Args, []string{"ls", "account", "--cached-only", "--json"}) || req.BrowserRelogin {
				t.Fatalf("watch conflict invoked %+v", req)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("watch conflict did not start account revalidation")
		}
	}
	assertCurrent := func() {
		t.Helper()
		if len(a.Accounts) != 3 || a.Accounts[0].Credential != "ok" || a.Accounts[0].Active || !a.Accounts[1].Active {
			t.Fatalf("unconfirmed watch replaced cached identity, auth or selection: %+v", a.Accounts)
		}
	}
	a.readAccountInventory(true)
	awaitRead()
	replies <- current
	receiveUpdate(t, updates)()
	assertCurrent()
	a.readAccountInventory(true)
	awaitRead()
	replies <- current
	preConflict := receiveUpdate(t, updates)
	now = now.Add(time.Second)
	latest.ObservedAt = now
	latest.Accounts[1].Usage = &Reading{Source: "cache", ObservedAt: now, Windows: []Window{{ID: "five_hour", Minutes: 300, Used: 25, ResetsAt: now.Add(time.Hour)}}}
	plaintext := []string{"/fixture/home/.claude/.credentials.json"}
	latest.ClaudePlaintext = &plaintext
	a.applyQuota(latest)
	a.applyQuota(latest)
	if !a.accountInventory.watchConflict || !slices.Equal(a.claudePlaintext, plaintext) {
		t.Fatalf("a conflicting watch did not replace the plaintext paths: %q", a.claudePlaintext)
	}
	preConflict()
	assertCurrent()
	if a.Accounts[2].Usage == nil || a.Accounts[2].Usage.Windows[0].Used != 25 || !a.accountInventory.watchConflict ||
		a.accountInventory.cancel != nil || !a.accountInventory.revalidate {
		t.Fatal("late watch did not retain compatible quota or respect the inventory cooldown")
	}
	a.menuBarQuotaPrefs = &MenuBarQuotaPreferences{}
	a.menuBarQuotaTarget = menuBarQuotaTarget{Mode: menuBarQuotaActive, Tool: "codex"}
	if got := a.MenuBarQuota(); got.Account != "" {
		t.Fatalf("tray selected an account despite conflicting global inventory: %+v", got)
	}
	a.menuBarQuotaTarget = menuBarQuotaTarget{Mode: menuBarQuotaFixed, Tool: "codex", Account: "side"}
	if got := a.MenuBarQuota(); got.Account != "" {
		t.Fatalf("tray used a registration absent from the conflicting inventory: %+v", got)
	}
	a.menuBarQuotaTarget = menuBarQuotaTarget{Mode: menuBarQuotaFixed, Tool: "claude", Account: "main"}
	if got := a.MenuBarQuota(); got.Account != "claude/main" || got.Periods[0] != (MenuBarQuotaGauge{Known: true, Used: 25}) {
		t.Fatalf("tray lost the compatible fixed account: %+v", got)
	}
	now = testNow.Add(managementRevalidationInterval)
	view := ui.NewTester(a.View, 450, 600)
	awaitRead()
	a.applyQuota(latest)
	view.Frame()
	replies <- current
	receiveUpdate(t, updates)()
	assertCurrent()
	if len(requests) != 0 || a.accountInventory.cancel != nil || a.accountInventory.revalidate {
		t.Fatal("duplicate old watch triggered another reconciliation")
	}
	now = now.Add(managementRevalidationInterval)
	latest.ObservedAt = now
	a.applyQuota(latest)
	awaitRead()
	assertCurrent()
	replies <- old
	preNewConflict := receiveUpdate(t, updates)
	isolated = []isolatedSelection{{Tool: "codex", Account: "main", Home: "/fixture/codex"}}
	latest.Isolated = &isolated
	a.applyQuota(latest)
	preNewConflict()
	assertCurrent()
	if !a.accountInventory.watchConflict {
		t.Fatal("confirmation started before a different watch conflict still unlocked switching")
	}
	now = now.Add(managementRevalidationInterval)
	view.Frame()
	awaitRead()
	replies <- []byte(strings.Replace(string(old), `"global_isolated":[]`, `"global_isolated":[{"tool":"codex","account":"main","home":"/fixture/codex"}]`, 1))
	receiveUpdate(t, updates)()
	if a.accountInventory.watchConflict || len(a.Accounts) != 2 || a.Accounts[0].Credential != "stale" || a.Accounts[0].GlobalMode != "isolated" {
		t.Fatalf("fresh cached confirmation of a later change was ignored: %+v", a.Accounts)
	}
}

func TestAccountInventoryWatchWithoutCredentialProbes(t *testing.T) {
	for _, mode := range []string{"local-only", "shared-file"} {
		t.Run(mode, func(t *testing.T) {
			a := testApp()
			now := testNow
			a.Now = func() time.Time { return now }
			a.Manage = func() {}
			updates := make(chan func(), 2)
			a.Publish = func(fn func()) { updates <- fn }
			generation := quotaRecordTime{Time: testNow.Add(-time.Hour)}
			requests := make(chan runner.ReadRequest, 2)
			reader, err := NewReader(filepath.Join(t.TempDir(), "kae"), func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				requests <- req
				raw := fmt.Appendf(nil, `{"schema_version":1,"global_isolated":[],"accounts":[{"tool":"codex","account":"side","active":true,"credential":"expiring","quota_generation":%q}]}`, generation.Format(time.RFC3339))
				return runner.ReadResult{Stdout: raw}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			a.ConfigureOverview(reader)
			a.Collector, a.collectionState = &Collector{localOnly: mode == "local-only"}, "collecting"
			if mode == "shared-file" {
				a.Collector.codexSharedFile = "main"
			}
			t.Cleanup(a.Close)
			isolated, active := []isolatedSelection{}, true
			snapshot := quotaSnapshot{Phase: "complete", ObservedAt: now, SelectionState: "known", Isolated: &isolated, Accounts: []quotaAccount{
				{Tool: "codex", Name: "side", Active: &active, QuotaGeneration: generation},
			}}
			a.applyQuota(snapshot)
			a.requestManagement(managementAccount)
			ui.NewTester(a.ManagementView, 820, 650)
			receiveUpdate(t, updates)()
			if req := <-requests; !slices.Equal(req.Args, []string{"ls", "account", "--cached-only", "--json"}) || req.BrowserRelogin {
				t.Fatalf("Account issuing credential check invoked %+v", req)
			}
			now = now.Add(time.Second)
			snapshot.ObservedAt = now
			a.applyQuota(snapshot)
			if row := a.Accounts[0]; row.Credential != "expiring" || row.SavedAuthObservedAt != testNow || a.accountInventory.revalidate {
				t.Fatalf("unprobed watch lost saved auth or triggered a reconciliation: %+v", row)
			}
			snapshot.Accounts[0].QuotaGeneration = quotaRecordTime{}
			a.applyQuota(snapshot)
			if row := a.Accounts[0]; row.Credential != "" || !row.SavedAuthObservedAt.IsZero() || len(requests) != 0 {
				t.Fatalf("omission retained auth without a verified registration: %+v", row)
			}
		})
	}
}

func TestAccountInventoryRevalidatesOnReturnWithCollectionStopped(t *testing.T) {
	a := testApp()
	t.Cleanup(a.Close)
	now := testNow
	a.Now = func() time.Time { return now }
	a.live = true
	a.collectionState = "stopped"
	a.Manage = func() {}
	a.Accounts = []Account{{Tool: "codex", Name: "main", Credential: "stale", Active: true, ReloginWarningStore: reloginWarningSavedCredential}}
	a.accountObservedAt = now
	updates := make(chan func(), 2)
	a.Publish = func(fn func()) { updates <- fn }
	calls := 0
	reader, err := NewReader(filepath.Join(t.TempDir(), "kae"), func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		calls++
		if !slices.Equal(req.Args, []string{"ls", "account", "--cached-only", "--json"}) || req.BrowserRelogin {
			t.Errorf("account refresh invoked %+v", req)
		}
		if calls == 1 {
			return runner.ReadResult{}, errRead
		}
		return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"accounts":[{"tool":"codex","account":"main","credential":"ok"},{"tool":"codex","account":"side","active":true}],"global_isolated":[],"global_selection":[{"tool":"codex","mode":"shared","account":"side"}]}`)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigureOverview(reader)
	view := ui.NewTester(a.View, 360, 560)
	label := a.text("reloginAction") + " · " + fmt.Sprintf(a.text("reloginSummaryExpired"), 1)
	if err := view.Click(label); err != nil {
		t.Fatal(err)
	}
	if !a.reloginOverviewOpen || a.accountInventory.cancel != nil {
		t.Fatal("opening with a recent complete reading should reuse the inventory")
	}
	a.HideOverview()
	a.ActivateOverview()
	now = now.Add(managementRevalidationInterval)
	view.Frame()
	if a.accountInventory.cancel == nil || !view.HasText(a.text("readingManagement")) || a.Accounts[0].Credential != "stale" {
		t.Fatal("resuming the list should keep the candidate visible during its revalidation")
	}
	a.ActivateOverview()
	a.requestManagement(managementAccount)
	management := ui.NewTester(a.ManagementView, 820, 650)
	receiveUpdate(t, updates)()
	if a.accountInventory.status != "unavailable" || a.Accounts[0].Credential != "stale" || a.accountObservedAt != testNow || calls != 1 {
		t.Fatal("a failed account read should retain the previous authentication and share one attempt across the two views")
	}
	a.ActivateManagement()
	management.Frame()
	if a.accountInventory.cancel != nil {
		t.Fatal("focusing Account again should respect the failed attempt's refresh interval")
	}
	now = now.Add(managementRevalidationInterval)
	management.Frame()
	receiveUpdate(t, updates)()
	if calls != 2 || a.accountInventory.status != "" || len(a.Accounts) != 2 || a.Accounts[0].Credential != "ok" ||
		a.Accounts[0].Active || !a.Accounts[1].Active || a.accountObservedAt != now || a.collectionState != "stopped" {
		t.Fatalf("Account revalidation did not apply the new auth and selection with collection stopped: %+v", a.Accounts)
	}
}

// A listing that arrives after a newer watch reading must not roll the display
// back, and must still replace it when it carries later attributable evidence.
// Readings use the CLI JSON shapes and pass through the real decoders.
// While a refresh-capable watch collects, it is the only quota reconciler: a
// listing supplies the inventory and saved authentication, a compatible row
// keeps the watch quota, and a changed row holds the listing reading until
// the next watch snapshot (desktop/DESIGN.md § Collection and forecasts).
func TestAccountInventoryKeepsWatchQuotaWhileWatchCollects(t *testing.T) {
	generation := quotaRecordTime{Time: testNow.Add(-time.Hour)}
	reset := testNow.Add(time.Hour)
	nano := func(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }
	usage := func(used float64, at time.Time) string {
		return fmt.Sprintf(`{"source":"cache","observed_at":%q,"windows":[{"id":"five_hour","minutes":300,"used_percent":%v,"resets_at":%q}],"observation":{"delivery":"cache_replay","time_basis":"unknown"}}`,
			nano(at), used, nano(reset))
	}
	for _, tc := range []struct {
		name        string
		refreshable bool
		editWatch   func(map[string]any)
		editListing func(map[string]any)
		// unknown records no single selected account and an inactive row;
		// noSelection reports no selection at all.
		unknown, noSelection bool
		want                 float64
		held                 bool
	}{
		{name: "compatible row keeps the watch quota", refreshable: true, want: 40},
		{name: "unknown selection is not held", refreshable: true, unknown: true, want: 40},
		{name: "unreported selection is not held", refreshable: true, noSelection: true, want: 40},
		{
			name: "unknown selection with a newly active row", refreshable: true, unknown: true, want: 30, held: true,
			editListing: func(row map[string]any) { row["active"] = true },
		},
		{
			name: "account recapture", refreshable: true, want: 30, held: true,
			editListing: func(row map[string]any) { row["quota_generation"] = nano(testNow.Add(-time.Minute)) },
		},
		{
			name: "changed credential", refreshable: true, want: 30, held: true,
			editListing: func(row map[string]any) { row["credential"] = "stale" },
		},
		{
			name: "watch reported a credential change", refreshable: true, want: 30, held: true,
			editWatch: func(row map[string]any) { row["state"] = "credential_changed" },
		},
		{name: "watch without stdin refresh shows the listing", want: 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.Now = func() time.Time { return testNow }
			process := &refreshableFakeWatch{fakeWatch: newFakeWatch()}
			if tc.refreshable {
				a.Collector = &Collector{enabled: true, process: process}
			} else {
				a.Collector = &Collector{enabled: true, process: newFakeWatch()}
			}
			a.collectionState = "collecting"
			selection := []globalSelection{{Tool: "claude", Mode: "shared", Account: "main"}}
			if tc.unknown {
				selection = []globalSelection{{Tool: "claude", Mode: "unknown"}}
			}
			row := func(fields map[string]any, usage string, edit func(map[string]any)) map[string]any {
				fields["usage"] = json.RawMessage(usage)
				if tc.unknown {
					fields["active"] = false
				}
				if tc.noSelection && fields["state"] != nil {
					// A watch without a selection report has no active state.
					delete(fields, "active")
				}
				if edit != nil {
					edit(fields)
				}
				return fields
			}
			marshal := func(v any) []byte {
				raw, err := json.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				return raw
			}
			watchRow := func() map[string]any {
				return row(map[string]any{
					"tool": "claude", "account": "main", "active": true, "credential": "ok", "state": "sampled",
					"quota_generation": nano(generation.Time), "forecasts": []any{},
					"quota_history": json.RawMessage(fmt.Sprintf(`[{"id":"five_hour","minutes":300,"latest_resets_at":%q,"trend":[{"observed_at":%q,"used_percent":40}]}]`, nano(reset), nano(testNow.Add(-time.Minute)))),
				}, usage(40, testNow.Add(-time.Minute)), tc.editWatch)
			}
			snapshot := func() []byte {
				fields := map[string]any{
					"schema_version": 1, "event": "snapshot", "phase": "complete", "observed_at": testNow, "selection_state": "known",
					"global_isolated": []any{}, "global_selection": selection, "accounts": []any{watchRow()},
				}
				if tc.noSelection {
					fields["selection_state"] = "unknown"
					delete(fields, "global_selection")
					delete(fields, "global_isolated")
				}
				return marshal(fields)
			}
			listingFields := map[string]any{
				"schema_version": 1, "global_isolated": []any{}, "global_selection": selection,
				"accounts": []any{row(map[string]any{
					"tool": "claude", "account": "main", "active": true, "credential": "ok", "quota_generation": nano(generation.Time),
				}, usage(30, testNow.Add(-2*time.Minute)), tc.editListing)},
			}
			if tc.noSelection {
				// The listing reports an unknown selection with no active row.
				listingFields["global_selection"] = []globalSelection{{Tool: "claude", Mode: "unknown"}}
				for _, account := range listingFields["accounts"].([]any) {
					account.(map[string]any)["active"] = false
				}
			}
			listing := marshal(listingFields)
			read, err := decodeQuota(cliJSON(t, snapshot()))
			if err != nil {
				t.Fatal(err)
			}
			a.applyQuota(read)
			watchShared := &Reading{Source: "cache", fromWatch: true}
			a.sharedClaudeUsage = watchShared
			applyListing := func() {
				t.Helper()
				result, err := decodeAccountInventory(cliJSON(t, listing))
				if err != nil {
					t.Fatal(err)
				}
				a.applyAccountInventory(result, testNow)
			}
			applyListing()
			shown := a.Accounts[0]
			// The shared Claude reading follows the Claude rows: a held row
			// shows the listing's, which has none here.
			if keep := tc.refreshable && !tc.held; (a.sharedClaudeUsage == watchShared) != keep {
				t.Fatalf("shared Claude reading kept = %v, want %v", a.sharedClaudeUsage == watchShared, keep)
			}
			if shown.Usage == nil || len(shown.Usage.Windows) != 1 || shown.Usage.Windows[0].Used != tc.want {
				t.Fatalf("displayed %+v, want %v", shown.Usage, tc.want)
			}
			if want := tc.want == 40; want != (len(shown.QuotaHistory) == 1) {
				t.Fatalf("history does not follow the displayed reading: %+v", shown.QuotaHistory)
			}
			if got := a.quotaReadingHeld(shown); got != tc.held {
				t.Fatalf("held = %v, want %v", got, tc.held)
			}
			if got := process.refreshes; got != map[bool]int{true: 1, false: 0}[tc.held] {
				t.Fatalf("watch refreshes = %d, held %v", got, tc.held)
			}
			for _, lang := range []struct {
				name     string
				japanese bool
				text     string
			}{
				{"en", false, "Checking quota after the account change"},
				{"ja", true, "アカウント変更後の利用枠を確認中"},
			} {
				a.Japanese = lang.japanese
				if got := strings.Contains(a.quotaRowUpdate(shown, testNow).text(), lang.text); got != tc.held {
					t.Fatalf("%s status %q, held %v", lang.name, a.quotaRowUpdate(shown, testNow).text(), tc.held)
				}
			}
			if !tc.held {
				return
			}
			// A later listing before any snapshot, after the request ended,
			// does not ask again.
			a.failWatchRefresh()
			applyListing()
			if process.refreshes != 1 || !a.awaitingWatchQuota(a.Accounts[0]) {
				t.Fatalf("repeated listings requested %d refreshes, held %v", process.refreshes, a.awaitingWatchQuota(a.Accounts[0]))
			}
			// A conflicting watch report drops the holds for the confirming listing.
			if rows := a.updateCompatibleWatchQuota(a.Accounts, true); rows[0].awaitingWatch {
				t.Fatal("a conflicting watch report kept the hold")
			}
			// Stopping the watch shows the listing as reported.
			a.collectionState = "stopped"
			if a.awaitingWatchQuota(a.Accounts[0]) {
				t.Fatal("a stopped watch still holds the listing row")
			}
			// The next watch snapshot reports the changed row and replaces the hold.
			a.collectionState = "collecting"
			tc.editWatch = tc.editListing
			next, err := decodeQuota(cliJSON(t, snapshot()))
			if err != nil {
				t.Fatal(err)
			}
			a.applyQuota(next)
			if a.Accounts[0].awaitingWatch || a.awaitingWatchQuota(a.Accounts[0]) {
				t.Fatal("the next watch snapshot left the row held")
			}
		})
	}
}

// Held rows ask the watch for one stdin refresh per listed inventory: the
// same inventory again does not ask until a scheduled snapshot, and a changed
// inventory asks once more (desktop/DESIGN.md § Collection and forecasts).
func TestAccountInventoryHoldRefreshFollowsTheListedInventory(t *testing.T) {
	reading := fmt.Sprintf(`{"source":"cache","observed_at":%q,"windows":[{"id":"five_hour","minutes":300,"used_percent":40,"resets_at":%q}],"observation":{"delivery":"cache_replay","time_basis":"unknown"}}`,
		testNow.Add(-time.Minute).UTC().Format(time.RFC3339), testNow.Add(time.Hour).UTC().Format(time.RFC3339))
	generation := testNow.Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	type step struct {
		// op: W scheduled snapshot, P refresh projection, L listing.
		op                   byte
		selected, credential string
		refreshes            int
		// held: "held" expects held rows, "clear" none, "" is not checked.
		held string
	}
	w := func(selected, credential string) step {
		return step{op: 'W', selected: selected, credential: credential, refreshes: -1}
	}
	p := func(selected, credential, held string) step {
		return step{op: 'P', selected: selected, credential: credential, refreshes: -1, held: held}
	}
	l := func(selected, credential string, refreshes int, held string) step {
		return step{op: 'L', selected: selected, credential: credential, refreshes: refreshes, held: held}
	}
	persistent := []step{w("main", "ok"), l("main", "ok", 1, "held"), w("main", "expiring")}
	for range 5 {
		persistent = append(persistent, l("main", "ok", 2, "held"), p("main", "expiring", "clear"))
	}
	persistent = append(persistent, w("main", "expiring"), l("main", "ok", 3, "held"))
	for _, tc := range []struct {
		name         string
		noGeneration bool
		steps        []step
	}{
		{
			name: "switch seen first by the watch, confirmed by the listing",
			steps: []step{
				w("main", "ok"), l("main", "ok", 0, "clear"), w("side", "ok"),
				l("side", "ok", 1, "held"), l("side", "ok", 1, "held"), p("side", "ok", "clear"), l("side", "ok", 1, "clear"),
			},
		},
		{
			name: "switch seen first by the watch, listing names another account",
			steps: []step{
				w("main", "ok"), l("main", "ok", 0, "clear"), w("side", "ok"),
				l("alt", "ok", 1, "held"), l("alt", "ok", 1, "held"), p("side", "ok", "clear"), l("alt", "ok", 1, "clear"),
			},
		},
		// A row without a generation is never compatible, so every listing
		// holds it; a scheduled snapshot forgets the request.
		{name: "persistent conflict without a generation", noGeneration: true, steps: persistent},
		{
			name: "transient mismatch, then a listing that agrees with the watch",
			steps: []step{
				w("main", "ok"), l("main", "ok", 0, "clear"), l("main", "expiring", 1, "held"),
				p("main", "stale", ""), l("main", "stale", 2, "held"), p("main", "stale", "clear"),
			},
		},
		{
			name: "a second switch asks again",
			steps: []step{
				w("main", "ok"), l("main", "ok", 0, "clear"), l("side", "ok", 1, "held"), p("side", "ok", "clear"),
				l("alt", "ok", 2, "held"), p("alt", "ok", "clear"),
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := func(selected, credential string, watch bool) []any {
				var out []any
				for _, name := range []string{"main", "side", "alt"} {
					row := map[string]any{"tool": "claude", "account": name, "active": name == selected, "credential": credential, "usage": json.RawMessage(reading)}
					if !tc.noGeneration {
						row["quota_generation"] = generation
					}
					if watch {
						row["state"], row["forecasts"] = "sampled", []any{}
					}
					out = append(out, row)
				}
				return out
			}
			marshal := func(v any) []byte {
				raw, err := json.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				return raw
			}
			selection := func(selected string) []globalSelection {
				return []globalSelection{{Tool: "claude", Mode: "shared", Account: selected}}
			}
			a := testApp()
			a.Now = func() time.Time { return testNow }
			process := &refreshableFakeWatch{fakeWatch: newFakeWatch()}
			a.Collector = &Collector{enabled: true, process: process}
			a.collectionState = "collecting"
			for i, s := range tc.steps {
				switch s.op {
				case 'W', 'P':
					fields := map[string]any{
						"schema_version": 1, "event": "snapshot", "phase": "complete", "observed_at": testNow, "selection_state": "known",
						"global_isolated": []any{}, "global_selection": selection(s.selected), "accounts": rows(s.selected, s.credential, true),
					}
					if s.op == 'P' {
						fields["refresh_projection"] = true
					}
					read, err := decodeQuota(cliJSON(t, marshal(fields)))
					if err != nil {
						t.Fatal(err)
					}
					a.applyQuota(read)
				case 'L':
					// The previous request has ended, so only the rule decides.
					a.cancelOverviewRead()
					result, err := decodeAccountInventory(cliJSON(t, marshal(map[string]any{
						"schema_version": 1, "global_isolated": []any{}, "global_selection": selection(s.selected),
						"accounts": rows(s.selected, s.credential, false),
					})))
					if err != nil {
						t.Fatal(err)
					}
					a.applyAccountInventory(result, testNow)
				}
				held := 0
				for _, row := range a.Accounts {
					if a.awaitingWatchQuota(row) {
						held++
					}
				}
				if s.refreshes >= 0 && process.refreshes != s.refreshes || s.held == "held" && held == 0 || s.held == "clear" && held != 0 {
					t.Fatalf("step %d (%c %s/%s): %d refreshes, %d held rows; want %d refreshes, %q",
						i, s.op, s.selected, s.credential, process.refreshes, held, s.refreshes, s.held)
				}
			}
		})
	}
}

// While the ordinary sign-in reminder is due, the terminal re-login copies the
// CLI's ordinary_relogin_command, the re-login that renews the login ordinary
// terminals read: the global one without a managed-login reference, the named
// one under it. Without that command the reminder offers no copy.
func TestOrdinaryClaudeReminderCopiesTheOrdinaryRelogin(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("choosing the command invoked the CLI runner")
		return runner.ReadResult{}, nil
	})
	generation := quotaRecordTime{Time: testNow.Add(-time.Hour)}
	a.Accounts = []Account{{
		Tool: "claude", Name: "main", Active: true, GlobalMode: "shared", Credential: "stale",
		QuotaGeneration: generation, ReloginCommand: claudeCommand("main"),
	}}
	a.claudeRenewal.report = automaticRenewalReport{status: "active", ordinaryReloginAccount: "main", ordinaryReloginGeneration: generation}
	main := a.Accounts[0]
	if !a.ordinaryClaudeReloginDue(main) {
		t.Fatal("the fixture's reminder is not due")
	}
	for _, command := range []string{"kae relogin claude", "kae relogin claude main"} {
		a.claudeRenewal.report.ordinaryReloginCommand = command
		if got := a.claudeTerminalReloginCommand(main); got != command || !a.canCopyClaudeRelogin(main) {
			t.Fatalf("due reminder copies %q, want %q", got, command)
		}
	}
	a.claudeRenewal.report.ordinaryReloginCommand = ""
	if got := a.claudeTerminalReloginCommand(main); got != "" || a.canCopyClaudeRelogin(main) {
		t.Fatalf("a reminder without the CLI's command copies %q", got)
	}
	a.claudeRenewal.report.ordinaryReloginAccount = ""
	if got := a.claudeTerminalReloginCommand(main); got != "kae relogin claude main" {
		t.Fatalf("without the reminder it copies %q", got)
	}
}
