package overview

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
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
		`"observed_at":"2026-12-10T01:05:00Z","actual_auth":"unknown","sessions":[` + rows + `],` +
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
	notices := []string{"switchSessionAdoptionUnverified", "switchSessionAdoptionCheck", "switchSessionAdoptionPending",
		"switchSessionAdoptionUnknown", "switchSessionAdoptionUnknownCheck"}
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
		ids[1]: {a.text("adoptionRow:adopted"), at.Local().Format(localDateTimeMinutes)},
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

func TestClaudeAdoptionReadsOnlyWhenDetailOpensOrRefreshes(t *testing.T) {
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
	// Rendering, collection, quota snapshots and ticks are not detail openings.
	adoptionDetail(a)
	a.applyQuota(quotaSnapshot{ObservedAt: testNow})
	a.readOverview(false, overviewReadTray)
	if calls.Load() != 0 {
		t.Fatal("a view, snapshot or refresh read Claude sessions automatically")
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

func TestClaudeAdoptionRejectsSupersededAndMismatchedReadings(t *testing.T) {
	updates := make(chan func(), 4)
	release := make(chan struct{})
	account := "side"
	a := testApp()
	a.live = true
	a.Reader, _ = NewReader(filepath.Join(t.TempDir(), "kae"), func(ctx context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		if release != nil {
			<-release
		}
		return runner.ReadResult{Stdout: []byte(claudeAdoptionJSON(account, claudeAdoptionRowsJSON))}, nil
	})
	a.Publish = func(fn func()) { updates <- fn }
	a.switchResult = adoptionResult("claude", "pending")
	a.readClaudeAdoption()
	// A later switch replaces the result before the callback arrives.
	a.switchResult = adoptionResult("claude", "unverified")
	a.resetAdoption()
	close(release)
	release = nil
	receiveUpdate(t, updates)()
	if a.adoption.claude != nil || adoptionDetail(a).HasText(a.text("adoptionRow:pending")) {
		t.Fatal("a superseded callback published rows")
	}
	// A reading for another account's switch is not shown.
	account = "alt"
	a.readClaudeAdoption()
	receiveUpdate(t, updates)()
	if a.adoption.claude == nil || adoptionDetail(a).HasText(a.text("adoptionRow:pending")) {
		t.Fatal("rows of another account's switch were shown")
	}
	// A reading older than the switch result is not shown either.
	account = "side"
	a.switchResultAt = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	a.readClaudeAdoption()
	receiveUpdate(t, updates)()
	if adoptionDetail(a).HasText(a.text("adoptionRow:pending")) {
		t.Fatal("a reading observed before the switch finished was shown")
	}
}

func TestClaudeAdoptionReadFailureAndBoundary(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "kae")
	for _, tc := range []struct {
		name, raw string
		fail, ok  bool
	}{
		{"valid", claudeAdoptionJSON("side", claudeAdoptionRowsJSON), false, true},
		{"empty", claudeAdoptionJSON("side", ""), false, true},
		{"exit", claudeAdoptionJSON("side", ""), true, false},
		{"unavailable", strings.Replace(claudeAdoptionJSON("side", ""), `"available"`, `"unavailable"`, 1), false, true},
		{"tool", strings.Replace(claudeAdoptionJSON("side", ""), `"claude"`, `"codex"`, 1), false, false},
		{"source", strings.Replace(claudeAdoptionJSON("side", ""), `"statusline"`, `"managed_server"`, 1), false, false},
		{"auth", strings.Replace(claudeAdoptionJSON("side", ""), `"unknown"`, `"main"`, 1), false, false},
		{"schema", strings.Replace(claudeAdoptionJSON("side", ""), `"schema_version":1`, `"schema_version":2`, 1), false, false},
		{"null sessions", strings.Replace(claudeAdoptionJSON("side", ""), `"sessions":[]`, `"sessions":null`, 1), false, false},
		{"id injection", claudeAdoptionJSON("side", `{"session_id":"a/b","adoption":{"state":"pending"}}`), false, false},
		{"duplicate id", claudeAdoptionJSON("side", `{"session_id":"a","adoption":{"state":"pending"}},{"session_id":"a","adoption":{"state":"pending"}}`), false, false},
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
			report, err := r.claudeAdoption(t.Context())
			if (err == nil) != tc.ok {
				t.Fatalf("error %v, report %+v", err, report)
			}
			if tc.name == "valid" && (len(report.Rows) != 5 || report.Adoption == nil || report.Adoption.Account != "side") {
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
		if !adoptionDetail(a).HasText(a.text("adoptionObserved") + " " + report.ObservedAt.Local().Format(localDateTimeMinutes) + " · " + a.text("sessionsStale")) {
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
	a.sessions = &sessionReport{ObservedAt: testNow, Adoption: &adoptionSummary{Account: "side"},
		Sessions: []sessionRow{{ThreadID: "thread-waiting", Adoption: &adoptionRow{State: "pending"}}}}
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
