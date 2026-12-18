package overview

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

const (
	claudeAdoptionEvidence = "2026-12-10T01:02:03Z"
	claudeAdoptionRowsJSON = `{"session_id":"claude-waiting","seen_at":"2026-12-10T01:00:00Z","adoption":{"state":"pending"}},` +
		`{"session_id":"claude-adopted","seen_at":"2026-12-10T01:00:00Z","adoption":{"state":"adopted","evidence_at":"` + claudeAdoptionEvidence + `"}},` +
		`{"session_id":"claude-previous","seen_at":"2026-12-10T01:00:00Z","adoption":{"state":"not_adopted"}},` +
		`{"session_id":"claude-unknown","seen_at":"2026-12-10T01:00:00Z","adoption":{"state":"unknown","reason":"indistinguishable"}},` +
		`{"session_id":"claude-future","seen_at":"2026-12-10T01:00:00Z","adoption":{"state":"future_state","reason":"CANARY","extra":1}},` +
		`{"session_id":"claude-uncovered","seen_at":"2026-12-10T01:00:00Z"}`
)

func claudeAdoptionJSON(account, rows string) string {
	return `{"schema_version":1,"tool":"claude","source":"statusline","scope":"real_home_shared","state":"available",` +
		`"observed_at":"2026-12-10T01:05:00Z","actual_auth":"unknown","truncated":false,"sessions":[` + rows + `],` +
		`"adoption":{"account":"` + account + `","switched_at":"2026-12-10T00:59:00Z","state":"pending"}}`
}

func adoptionResult(tool, state string) *switchOutcome {
	return &switchOutcome{
		Target:    switchTarget{Tool: tool, Account: "side"},
		Confirmed: true, Applied: true, SessionAdoption: state,
	}
}

func adoptionDetail(a *App) *ui.Tester {
	return ui.NewTester(func(c *ui.Context) { a.switchOperation(c, false, nil) }, 450, 1200)
}

func TestSwitchReportParsesSessionAdoptionState(t *testing.T) {
	for _, tc := range []struct {
		name, tool, field string
		preview           bool
		want              string
	}{
		{"unverified", "claude", `,"session_adoption":"unverified"`, false, "unverified"},
		{"pending", "claude", `,"session_adoption":"pending"`, false, "pending"},
		{"unknown", "codex", `,"session_adoption":"unknown"`, false, "unknown"},
		{"pending Codex", "codex", `,"session_adoption":"pending"`, false, "pending"},
		{"adopted is not a switch-time value", "claude", `,"session_adoption":"adopted"`, false, "unverified"},
		{"not_adopted is not a switch-time value", "codex", `,"session_adoption":"not_adopted"`, false, "unverified"},
		{"future value", "claude", `,"session_adoption":"verified-by-magic"`, false, "unverified"},
		{"older CLI", "claude", "", false, ""},
		{"preview", "claude", `,"session_adoption":"pending"`, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := strings.Replace(switchToolJSON(tc.tool, tc.preview, false), `,"actions":`, tc.field+`,"actions":`, 1)
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(raw)}, nil
			})
			result := a.Switcher.execute(t.Context(), switchTarget{Tool: tc.tool, Account: "side"}, tc.preview)
			if !result.Confirmed || result.SessionAdoption != tc.want {
				t.Fatalf("session_adoption %q parsed as %q, want %q", tc.field, result.SessionAdoption, tc.want)
			}
		})
	}
}

func TestSwitchAdoptionLineByReportedState(t *testing.T) {
	notices := []string{
		"switchSessionAdoptionUnverified", "switchSessionAdoptionCheck", "switchSessionAdoptionPending",
		"switchSessionAdoptionUnknown", "switchSessionAdoptionUnknownCheck",
	}
	for _, japanese := range []bool{false, true} {
		for _, tc := range []struct{ state, want string }{
			{"unverified", "switchSessionAdoptionUnverified"},
			{"pending", "switchSessionAdoptionPending"},
			{"unknown", "switchSessionAdoptionUnknown"},
		} {
			a := testApp()
			a.Japanese = japanese
			a.switchResult = adoptionResult("claude", tc.state)
			detail := adoptionDetail(a)
			for _, key := range notices {
				if detail.HasText(a.text(key)) != (key == tc.want) {
					t.Fatalf("%s japanese=%v: wrong adoption line %s in %q", tc.state, japanese, key, detail.Texts())
				}
			}
			// The short overview result never states adoption.
			status := ui.NewTester(a.quickSwitchStatus, 450, 320)
			node, ok := status.Access(a.text("quickSwitchViewResult"))
			if !ok {
				t.Fatal("missing overview result")
			}
			for _, key := range notices {
				if text := a.text(key); status.HasText(text) || strings.Contains(node.Description, text) {
					t.Fatalf("short overview result stated adoption %s", key)
				}
			}
		}
	}
}

func TestSwitchAdoptionMergesWithUnobservedSessionCheck(t *testing.T) {
	for _, tc := range []struct{ state, merged string }{
		{"unverified", "switchSessionAdoptionCheck"},
		{"unknown", "switchSessionAdoptionUnknownCheck"},
	} {
		a := testApp()
		a.switchResult = adoptionResult("codex", tc.state)
		a.switchResult.Residents = []switchResident{{Kind: "session", Outcome: "warned", Observed: "unknown"}}
		detail := adoptionDetail(a)
		if !detail.HasText(a.text(tc.merged)) || detail.HasText(a.text("residentKind:session")+": "+a.text("residentOutcome:warned")) {
			t.Fatalf("%s: adoption and session check not stated once: %q", tc.state, detail.Texts())
		}
	}
	a := testApp()
	a.switchResult = adoptionResult("codex", "pending")
	a.switchResult.Residents = []switchResident{{Kind: "session", Outcome: "warned", Observed: "unknown"}}
	if detail := adoptionDetail(a); !detail.HasText(a.text("residentKind:session") + ": " + a.text("residentOutcome:warned")) {
		t.Fatal("pending hid the unobserved session check")
	}
}

func assertAdoptionRows(t *testing.T, a *App, ids []string) {
	t.Helper()
	at, _ := time.Parse(time.RFC3339, claudeAdoptionEvidence)
	detail := adoptionDetail(a)
	tool := a.switchResult.Target.Tool
	want := map[string][]string{
		ids[0]: {a.text("adoptionRow:pending")},
		ids[1]: {a.text("adoptionRow:adopted"), at.Local().Format("01/02 15:04")},
		ids[2]: {a.text("adoptionRow:not_adopted"), a.text("adoptionAction:" + tool)},
		ids[3]: {a.text("adoptionRow:unknown"), a.text("adoptionReason:indistinguishable")},
		// An unfamiliar state is not verified, and its free text is never shown.
		ids[4]: {a.text("adoptionRow:unknown")},
	}
	for id, texts := range want {
		for _, text := range texts {
			if text == "" || !detail.HasText(text) {
				t.Fatalf("row %s lacks %q: %q", id, text, detail.Texts())
			}
		}
		if !detail.HasText(sessionIDSuffix(id)) {
			t.Fatalf("row %s missing: %q", id, detail.Texts())
		}
	}
	if detail.HasText("CANARY") || detail.HasText(sessionIDSuffix("claude-uncovered")) {
		t.Fatalf("unrecognised reason or uncovered session displayed: %q", detail.Texts())
	}
}

// A row state or reason this version does not know reads as unknown without a
// reason, and evidence stays only on adopted.
func TestAdoptionRowNormalized(t *testing.T) {
	at := time.Date(2026, 12, 10, 1, 2, 3, 0, time.UTC)
	for _, tc := range []struct {
		name      string
		row, want adoptionRow
	}{
		{"unknown state", adoptionRow{State: "future_state", Reason: "indistinguishable"}, adoptionRow{State: adoptionUnknown, Reason: "indistinguishable"}},
		{"unknown reason", adoptionRow{State: adoptionUnknown, Reason: "CANARY"}, adoptionRow{State: adoptionUnknown}},
		{"reason on a settled state", adoptionRow{State: adoptionPending, Reason: "no_window"}, adoptionRow{State: adoptionPending}},
		{"account choice on pending", adoptionRow{State: adoptionPending, Reason: "account_choice"}, adoptionRow{State: adoptionPending, Reason: "account_choice"}},
		{"account choice on unknown", adoptionRow{State: adoptionUnknown, Reason: "account_choice"}, adoptionRow{State: adoptionUnknown}},
		{"account choice on adopted", adoptionRow{State: adoptionAdopted, Reason: "account_choice"}, adoptionRow{State: adoptionAdopted}},
		{"evidence on adopted", adoptionRow{State: adoptionAdopted, EvidenceAt: &at}, adoptionRow{State: adoptionAdopted, EvidenceAt: &at}},
		{"evidence on not adopted", adoptionRow{State: adoptionNotAdopted, EvidenceAt: &at}, adoptionRow{State: adoptionNotAdopted}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.row.normalized(); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestSwitchDetailShowsClaudeAdoptionRowsInBothLanguages(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		updates := make(chan func(), 4)
		var calls atomic.Int32
		a := testApp()
		a.live = true
		a.Reader, _ = NewReader(filepath.Join(t.TempDir(), "kae"), func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
			calls.Add(1)
			if !reflect.DeepEqual(req.Args, []string{"sessions", "claude", "--json"}) {
				t.Errorf("unexpected CLI call %v", req.Args)
			}
			return runner.ReadResult{Stdout: []byte(claudeAdoptionJSON("side", claudeAdoptionRowsJSON))}, nil
		})
		a.Japanese = japanese
		a.Publish = func(fn func()) { updates <- fn }
		a.switchResult = adoptionResult("claude", "pending")
		a.showQuickSwitchOperation()
		receiveUpdate(t, updates)()
		if calls.Load() != 1 {
			t.Fatalf("opening the detail made %d reads", calls.Load())
		}
		assertAdoptionRows(t, a, []string{"claude-waiting", "claude-adopted", "claude-previous", "claude-unknown", "claude-future"})
		if !japanese {
			continue
		}
		for _, want := range []string{"次のリクエスト待ち", "新しいログインで処理済み", "前のログインのまま", "確認できません"} {
			if !adoptionDetail(a).HasText(want) {
				t.Fatalf("missing Japanese label %q", want)
			}
		}
	}
}

// Pins the direct references to the Claude read: the detail opening, a result
// published into an open detail, the management panel opening, and the manual
// refresh button. Who calls those entry points, and closures declared at
// package level, are outside this check; switchAdoptionView is a render
// function, so TestClaudeAdoptionReadsWhenDetailOpensOrRefreshes covers that
// rendering alone does not read.
func TestClaudeAdoptionReadHasOnlyDeliberateTriggers(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	allowed := []string{"showQuickSwitchOperation", "applySwitchPlan", "requestManagementFor", "switchAdoptionView"}
	found := map[string]bool{}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "readClaudeAdoption" {
					if !slices.Contains(allowed, fn.Name.Name) {
						t.Errorf("%s references the Claude session read from %s", name, fn.Name.Name)
					}
					found[fn.Name.Name] = true
				}
				return true
			})
		}
	}
	for _, name := range allowed {
		if !found[name] {
			t.Errorf("expected trigger %s is gone", name)
		}
	}
}

func TestClaudeAdoptionReadsWhenDetailOpensOrRefreshes(t *testing.T) {
	updates := make(chan func(), 4)
	var calls atomic.Int32
	a := testApp()
	a.live = true
	a.Reader, _ = NewReader(filepath.Join(t.TempDir(), "kae"), func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		calls.Add(1)
		return runner.ReadResult{Stdout: []byte(claudeAdoptionJSON("side", claudeAdoptionRowsJSON))}, nil
	})
	a.Publish = func(fn func()) { updates <- fn }
	a.switchResult = adoptionResult("claude", "pending")
	adoptionDetail(a)
	if calls.Load() != 0 {
		t.Fatal("rendering the detail read Claude sessions")
	}
	a.showQuickSwitchOperation()
	receiveUpdate(t, updates)()
	detail := adoptionDetail(a)
	if calls.Load() != 1 {
		t.Fatalf("detail opening made %d reads", calls.Load())
	}
	if err := detail.Click(a.text("adoptionRefresh")); err != nil {
		t.Fatal(err)
	}
	receiveUpdate(t, updates)()
	if calls.Load() != 2 {
		t.Fatalf("manual refresh made %d total reads", calls.Load())
	}
}

func TestCodexResultDetailOpeningNeverCallsTheCLI(t *testing.T) {
	var calls atomic.Int32
	a := testApp()
	a.live = true
	a.Reader, _ = NewReader(filepath.Join(t.TempDir(), "kae"), func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		calls.Add(1)
		return runner.ReadResult{}, errRead
	})
	a.Publish = func(fn func()) { t.Error("a Codex detail published a CLI result"); fn() }
	a.switchResult = adoptionResult("codex", "pending")
	a.showQuickSwitchOperation()
	adoptionDetail(a)
	a.requestManagement(managementProject)
	// A read starts synchronously by setting the cancel func.
	if a.adoption.cancel != nil || calls.Load() != 0 {
		t.Fatalf("a Codex result detail made %d CLI calls", calls.Load())
	}
}

func TestClaudeResultPublishedIntoOpenDetailIsReadOnce(t *testing.T) {
	updates := make(chan func(), 8)
	var sessionCalls atomic.Int32
	a := switchApp(t, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		preview := slices.Contains(req.Args, "--dry-run")
		raw := strings.Replace(switchToolJSON("claude", preview, false), `,"actions":`, `,"session_adoption":"pending","actions":`, 1)
		return runner.ReadResult{Stdout: []byte(raw)}, nil
	})
	a.Reader, _ = NewReader(a.Switcher.binary, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		if len(req.Args) > 1 && req.Args[0] == "sessions" && req.Args[1] == "claude" {
			sessionCalls.Add(1)
			return runner.ReadResult{Stdout: []byte(claudeAdoptionJSON("side", claudeAdoptionRowsJSON))}, nil
		}
		return runner.ReadResult{}, errRead
	})
	a.Publish = func(fn func()) { updates <- fn }
	a.startQuickSwitch("claude/side")
	receiveUpdate(t, updates)()
	a.applySwitch()
	if !a.switchApplying {
		t.Fatal("review did not apply")
	}
	if !a.quickSwitchOpen {
		t.Fatal("applying from review closed the detail")
	}
	deadline := time.After(3 * time.Second)
	for a.adoption.report == nil {
		select {
		case update := <-updates:
			update()
		case <-deadline:
			t.Fatalf("rows never arrived; reads %d", sessionCalls.Load())
		}
	}
	// Run what is already queued; a second read would start synchronously in
	// one of these and leave its cancel func set.
	for drained := false; !drained; {
		select {
		case update := <-updates:
			update()
		default:
			drained = true
		}
	}
	if a.adoption.cancel != nil || sessionCalls.Load() != 1 || !adoptionDetail(a).HasText(a.text("adoptionRow:pending")) {
		t.Fatalf("result published into an open detail made %d reads", sessionCalls.Load())
	}
}

func TestClaudeAdoptionRejectsSupersededAndMismatchedReadings(t *testing.T) {
	newApp := func(account *string, release chan struct{}) (*App, chan func()) {
		updates := make(chan func(), 4)
		a := testApp()
		a.live = true
		a.Reader, _ = NewReader(filepath.Join(t.TempDir(), "kae"), func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
			if release != nil {
				<-release
			}
			return runner.ReadResult{Stdout: []byte(claudeAdoptionJSON(*account, claudeAdoptionRowsJSON))}, nil
		})
		a.Publish = func(fn func()) { updates <- fn }
		a.switchResult = adoptionResult("claude", "pending")
		return a, updates
	}
	side := "side"
	// The guards, not context cancellation, reject these callbacks: the
	// read's context stays live while the state it answers is replaced.
	t.Run("result replaced", func(t *testing.T) {
		release := make(chan struct{})
		a, updates := newApp(&side, release)
		a.readClaudeAdoption()
		a.switchResult = adoptionResult("claude", "unverified")
		close(release)
		receiveUpdate(t, updates)()
		if a.adoption.report != nil || a.adoption.failed {
			t.Fatal("a callback for a replaced result published")
		}
	})
	t.Run("generation advanced", func(t *testing.T) {
		release := make(chan struct{})
		a, updates := newApp(&side, release)
		a.readClaudeAdoption()
		a.adoption.generation++
		close(release)
		receiveUpdate(t, updates)()
		if a.adoption.report != nil || a.adoption.failed {
			t.Fatal("a callback of an older generation published")
		}
	})
	t.Run("reset cancels", func(t *testing.T) {
		release := make(chan struct{})
		a, updates := newApp(&side, release)
		a.readClaudeAdoption()
		a.adoption.reset()
		close(release)
		receiveUpdate(t, updates)()
		if a.adoption.report != nil || adoptionDetail(a).HasText(a.text("adoptionRow:pending")) {
			t.Fatal("a reset read published rows")
		}
	})
	t.Run("another account", func(t *testing.T) {
		other := "alt"
		a, updates := newApp(&other, nil)
		a.readClaudeAdoption()
		receiveUpdate(t, updates)()
		if a.adoption.report == nil || adoptionDetail(a).HasText(a.text("adoptionRow:pending")) {
			t.Fatal("rows of another account's switch were shown")
		}
	})
	t.Run("observed before the switch finished", func(t *testing.T) {
		a, updates := newApp(&side, nil)
		a.switchResultAt = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
		a.readClaudeAdoption()
		receiveUpdate(t, updates)()
		if adoptionDetail(a).HasText(a.text("adoptionRow:pending")) {
			t.Fatal("a reading observed before the switch finished was shown")
		}
	})
}

func TestClaudeAdoptionReadFailureAndBoundary(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "kae")
	row := func(id string) string {
		return `{"session_id":"` + id + `","seen_at":"2026-12-10T01:00:00Z","adoption":{"state":"pending"}}`
	}
	manyRows := func(n int) string {
		rows := make([]string, n)
		for i := range rows {
			rows[i] = row(fmt.Sprintf("claude-%d", i))
		}
		return strings.Join(rows, ",")
	}
	registryRow := func(id, status, cwd string) string {
		place := ""
		if cwd != "" {
			place = `,"cwd":"` + cwd + `"`
		}
		return `{"session_id":"` + id + `","registry":{"status":"` + status + `","started_at":"2026-12-10T00:00:00Z"` + place + `}}`
	}
	withRegistry := func(raw string) string {
		return strings.Replace(raw, `"truncated":false,"sessions"`, `"truncated":false,"registry":{"state":"available","truncated":false},"sessions"`, 1)
	}
	for _, tc := range []struct {
		name, raw string
		fail, ok  bool
		wantRows  int
	}{
		{"valid", claudeAdoptionJSON("side", claudeAdoptionRowsJSON), false, true, 5},
		{"empty", claudeAdoptionJSON("side", ""), false, true, 0},
		{"exit", claudeAdoptionJSON("side", ""), true, false, 0},
		{"unavailable", strings.Replace(claudeAdoptionJSON("side", ""), `"available"`, `"unavailable"`, 1), false, true, 0},
		{"tool", strings.Replace(claudeAdoptionJSON("side", ""), `"claude"`, `"codex"`, 1), false, false, 0},
		{"source", strings.Replace(claudeAdoptionJSON("side", ""), `"statusline"`, `"managed_server"`, 1), false, false, 0},
		{"auth", strings.Replace(claudeAdoptionJSON("side", ""), `"unknown"`, `"main"`, 1), false, false, 0},
		{"schema", strings.Replace(claudeAdoptionJSON("side", ""), `"schema_version":1`, `"schema_version":2`, 1), false, false, 0},
		{"null sessions", strings.Replace(claudeAdoptionJSON("side", ""), `"sessions":[]`, `"sessions":null`, 1), false, false, 0},
		{"id injection", claudeAdoptionJSON("side", `{"session_id":"a/b","seen_at":"2026-12-10T01:00:00Z","adoption":{"state":"pending"}}`), false, false, 0},
		{"duplicate id", claudeAdoptionJSON("side", row("a")+","+row("a")), false, false, 0},
		{"unknown field", strings.Replace(claudeAdoptionJSON("side", ""), `"tool":"claude"`, `"tool":"claude","token":"CANARY"`, 1), false, false, 0},
		{"unknown row field", claudeAdoptionJSON("side", strings.Replace(row("a"), `"session_id"`, `"prompt":"CANARY","session_id"`, 1)), false, false, 0},
		{"missing truncated", strings.Replace(claudeAdoptionJSON("side", ""), `"truncated":false,`, "", 1), false, false, 0},
		{"trailing data", claudeAdoptionJSON("side", "") + ` {"CANARY":true}`, false, false, 0},
		{"max rows", claudeAdoptionJSON("side", manyRows(2*sessionRowLimit)), false, true, 2 * sessionRowLimit},
		{"excess rows", claudeAdoptionJSON("side", manyRows(2*sessionRowLimit+1)), false, false, 0},
		{"registry rows", withRegistry(claudeAdoptionJSON("side", row("a")+","+registryRow("b", "idle", "/code/side-project"))), false, true, 1},
		{"registry row without a registry reading", claudeAdoptionJSON("side", registryRow("b", "idle", "")), false, false, 0},
		{"unknown registry state", strings.Replace(withRegistry(claudeAdoptionJSON("side", "")), `"state":"available","truncated":false}`, `"state":"maybe","truncated":false}`, 1), false, false, 0},
		{"registry without truncated", strings.Replace(withRegistry(claudeAdoptionJSON("side", "")), `,"truncated":false}`, `}`, 1), false, false, 0},
		{"row from no source", withRegistry(claudeAdoptionJSON("side", `{"session_id":"a"}`)), false, false, 0},
		{"relative registry cwd", withRegistry(claudeAdoptionJSON("side", registryRow("b", "idle", "code/side-project"))), false, false, 0},
		{"unknown registry row field", withRegistry(claudeAdoptionJSON("side", strings.Replace(registryRow("b", "idle", ""), `"status"`, `"name":"CANARY","status"`, 1))), false, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := NewReader(binary, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				if !reflect.DeepEqual(req, runner.ReadRequest{Binary: binary, Dir: filepath.Dir(binary), Args: []string{"sessions", "claude", "--json"}}) {
					t.Error("nonfixed Claude session request", req)
				}
				if tc.fail {
					return runner.ReadResult{ExitCode: 1}, errors.New("CANARY")
				}
				return runner.ReadResult{Stdout: []byte(tc.raw)}, nil
			})
			report, err := r.claudeSessions(t.Context())
			if (err == nil) != tc.ok {
				t.Fatalf("error %v, report %+v", err, report)
			}
			if tc.ok && tc.wantRows > 0 && (len(report.Rows) != tc.wantRows || report.Adoption == nil || report.Adoption.Account != "side") {
				t.Fatalf("covered rows or summary lost: %+v", report)
			}
		})
	}
	// A failed or unavailable reading shows a failure line, never rows.
	updates := make(chan func(), 2)
	a := testApp()
	a.live = true
	a.Reader, _ = NewReader(binary, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{}, errRead
	})
	a.Publish = func(fn func()) { updates <- fn }
	a.switchResult = adoptionResult("claude", "pending")
	a.readClaudeAdoption()
	receiveUpdate(t, updates)()
	if !adoptionDetail(a).HasText(a.text("adoptionFailed")) {
		t.Fatal("failed read not stated")
	}
}

const codexAdoptionSessions = `{"thread_id":"thread-waiting","status":"idle","active_flags":[],"adoption":{"state":"pending"}},` +
	`{"thread_id":"thread-adopted","status":"idle","active_flags":[],"adoption":{"state":"adopted","evidence_at":"` + claudeAdoptionEvidence + `"}},` +
	`{"thread_id":"thread-previous","status":"idle","active_flags":[],"adoption":{"state":"not_adopted"}},` +
	`{"thread_id":"thread-unknown","status":"idle","active_flags":[],"adoption":{"state":"unknown","reason":"indistinguishable"}},` +
	`{"thread_id":"thread-future","status":"idle","active_flags":[],"adoption":{"state":"future_state","reason":"CANARY","extra":1}},` +
	`{"thread_id":"thread-uncovered","status":"idle","active_flags":[]}`

func codexAdoptionJSON(account string) string {
	return `{"schema_version":1,"tool":"codex","source":"managed_server","scope":"real_home_managed","state":"available","observed_at":"2026-12-10T01:05:00Z","actual_auth":"unknown","truncated":false,` +
		`"sessions":[` + codexAdoptionSessions + `],"adoption":{"account":"` + account + `","switched_at":"2026-12-10T00:59:00Z","state":"not_adopted","extra":true}}`
}

func TestCodexAdoptionRowsComeFromTheManualSessionReading(t *testing.T) {
	var calls atomic.Int32
	binary := filepath.Join(t.TempDir(), "kae")
	r, _ := NewReader(binary, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		calls.Add(1)
		return runner.ReadResult{Stdout: []byte(codexAdoptionJSON("side"))}, nil
	})
	report, err := r.sessions(t.Context())
	if err != nil || report.Adoption == nil || report.Adoption.Account != "side" || report.Sessions[0].Adoption == nil || report.Sessions[5].Adoption != nil {
		t.Fatalf("adoption fields not parsed leniently: %+v, %v", report, err)
	}
	for _, japanese := range []bool{false, true} {
		a := testApp()
		a.Japanese = japanese
		a.Reader = r
		a.switchResult = adoptionResult("codex", "pending")
		calls.Store(0)
		if detail := adoptionDetail(a); !detail.HasText(a.text("adoptionCodexHint")) || calls.Load() != 0 {
			t.Fatalf("hint missing or the detail connected: %q", detail.Texts())
		}
		a.sessions = &report
		assertAdoptionRows(t, a, []string{"thread-waiting", "thread-adopted", "thread-previous", "thread-unknown", "thread-future"})
		if calls.Load() != 0 {
			t.Fatal("rendering Codex rows called the CLI")
		}
		// A stale reading keeps its rows but says so.
		a.sessionStale = true
		if !adoptionDetail(a).HasText(a.text("sessionsStale")) {
			t.Fatal("stale Codex reading not marked")
		}
		a.sessionStale = false
		// Another account's switch or a reading from before this switch is not shown.
		other := report
		other.Adoption = &adoptionSummary{Account: "alt"}
		a.sessions = &other
		if adoptionDetail(a).HasText(a.text("adoptionRow:pending")) {
			t.Fatal("rows of another account's switch were shown")
		}
		a.sessions = &report
		a.switchResultAt = report.ObservedAt.Add(time.Second)
		if adoptionDetail(a).HasText(a.text("adoptionRow:pending")) {
			t.Fatal("a reading observed before the switch finished was shown")
		}
	}
}

func TestAdoptionRowsAreIsolatedToAppliedSharedSwitch(t *testing.T) {
	a := testApp()
	a.sessions = &sessionReport{
		ObservedAt: testNow, Adoption: &adoptionSummary{Account: "side"},
		Sessions: []sessionRow{{ThreadID: "thread-waiting", Adoption: &adoptionRow{State: "pending"}}},
	}
	for _, result := range []*switchOutcome{
		{Target: switchTarget{Tool: "codex", Account: "side", Mode: switchIsolated}, Confirmed: true, Applied: true, SessionAdoption: "pending"},
		{Target: switchTarget{Tool: "codex", Account: "side"}, Confirmed: true, Applied: true},
	} {
		a.switchResult = result
		if adoptionDetail(a).HasText(a.text("adoptionRow:pending")) {
			t.Fatalf("rows shown for %+v", result)
		}
	}
}
