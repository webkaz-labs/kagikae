package overview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"os"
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
	sessionsObservedAt = "2026-11-17T01:02:03.123456789Z"
	sessionsJSON       = `{"schema_version":1,"tool":"codex","source":"managed_server","scope":"real_home_managed","state":"available","observed_at":"` + sessionsObservedAt + `","actual_auth":"unknown","truncated":false,"sessions":[{"thread_id":"thread-main","session_id":"session-side","status":"active","active_flags":["waiting_on_approval"],"cwd":"/fixture/side-project"},{"thread_id":"thread-alt","status":"not_loaded","active_flags":[]}]}`
)

func sessionApp(t *testing.T, run runner.ReadRun) *App {
	t.Helper()
	a := testApp()
	a.live = true
	a.ManagementAccount = "codex/main"
	a.SessionTool = "codex"
	a.Reader, _ = NewReader(filepath.Join(t.TempDir(), "kae"), run)
	return a
}

func TestSessionReaderBoundary(t *testing.T) {
	reader, _ := NewReader(filepath.Join(t.TempDir(), "kae"), nil)
	if reader != nil {
		t.Fatal("nil runner accepted")
	}
	rows := make([]string, 31)
	for i := range rows {
		rows[i] = fmt.Sprintf(`{"thread_id":"thread-extra-%d","status":"idle","active_flags":[]}`, i)
	}
	fixtureRows := sessionsJSON[strings.Index(sessionsJSON, `[{"thread_id"`)+1 : len(sessionsJSON)-2]
	maxRows := strings.Replace(sessionsJSON, fixtureRows, fixtureRows+","+strings.Join(rows[:30], ","), 1)
	excessRows := strings.Replace(sessionsJSON, fixtureRows, fixtureRows+","+strings.Join(rows, ","), 1)
	for _, test := range []struct {
		name, raw, state string
		warning, failure bool
	}{
		{"available", sessionsJSON, "available", false, false},
		{"warning", sessionsJSON, "partial", true, false},
		{"partial", strings.Replace(sessionsJSON, `"available"`, `"partial"`, 1), "partial", false, false},
		{"max rows", maxRows, "available", false, false},
		{"excess rows", excessRows, "", false, false},
		{"truncated partial", strings.Replace(strings.Replace(sessionsJSON, `"available"`, `"partial"`, 1), `"truncated":false`, `"truncated":true`, 1), "partial", false, false},
		{"truncated available", strings.Replace(sessionsJSON, `"truncated":false`, `"truncated":true`, 1), "", false, false},
		{"empty", strings.Replace(sessionsJSON, sessionsJSON[strings.Index(sessionsJSON, `[{"thread_id"`):len(sessionsJSON)-1], `[]`, 1), "available", false, false},
		{"unavailable", `{"schema_version":1,"tool":"codex","source":"managed_server","scope":"real_home_managed","state":"unavailable","observed_at":"2026-11-17T01:02:03Z","actual_auth":"unknown","truncated":false,"sessions":[]}`, "unavailable", false, false},
		{"unsupported", `{"schema_version":1,"tool":"codex","source":"managed_server","scope":"real_home_managed","state":"unsupported","observed_at":"2026-11-17T01:02:03Z","actual_auth":"unknown","truncated":false,"sessions":[]}`, "unsupported", false, false},
		{"exit", sessionsJSON, "", false, true},
		{"unknown field", strings.Replace(sessionsJSON, `"tool":"codex"`, `"tool":"codex","token":"CANARY"`, 1), "", false, false},
		{"unknown nested field", strings.Replace(sessionsJSON, `"thread_id":"thread-main"`, `"thread_id":"thread-main","prompt":"CANARY"`, 1), "", false, false},
		{"schema", strings.Replace(sessionsJSON, `"schema_version":1`, `"schema_version":2`, 1), "", false, false},
		{"scope", strings.Replace(sessionsJSON, `"real_home_managed"`, `"other_server"`, 1), "", false, false},
		{"auth", strings.Replace(sessionsJSON, `"unknown"`, `"main"`, 1), "", false, false},
		{"missing bool", strings.Replace(sessionsJSON, `"truncated":false,`, ``, 1), "", false, false},
		{"zero time", strings.Replace(sessionsJSON, `2026-11-17T01:02:03.123456789Z`, `0001-01-01T00:00:00Z`, 1), "", false, false},
		{"bad time", strings.Replace(sessionsJSON, `2026-11-17T01:02:03.123456789Z`, `CANARY`, 1), "", false, false},
		{"id injection", strings.Replace(sessionsJSON, `thread-main`, `thread/main`, 1), "", false, false},
		{"id bound", strings.Replace(sessionsJSON, `thread-main`, strings.Repeat("a", 129), 1), "", false, false},
		{"session id", strings.Replace(sessionsJSON, `session-side`, `CANARY\n`, 1), "", false, false},
		{"cwd", strings.Replace(sessionsJSON, `/fixture/side-project`, `/fixture/../CANARY`, 1), "", false, false},
		{"status", strings.Replace(sessionsJSON, `"active"`, `"CANARY"`, 1), "", false, false},
		{"flag", strings.Replace(sessionsJSON, `waiting_on_approval`, `CANARY`, 1), "", false, false},
		{"idle flags", strings.Replace(sessionsJSON, `"status":"active"`, `"status":"idle"`, 1), "", false, false},
		{"not loaded flags", strings.Replace(sessionsJSON, `"status":"active"`, `"status":"not_loaded"`, 1), "", false, false},
		{"system error flags", strings.Replace(sessionsJSON, `"status":"active"`, `"status":"system_error"`, 1), "", false, false},
		{"unknown status flags", strings.Replace(sessionsJSON, `"status":"active"`, `"status":"unknown"`, 1), "", false, false},
		{"missing flags", strings.Replace(sessionsJSON, `,"active_flags":[]`, ``, 1), "", false, false},
		{"invalid utf8", strings.Replace(sessionsJSON, `/fixture/side-project`, "/fixture/\xff", 1), "", false, false},
		{"null sessions", strings.Replace(sessionsJSON, sessionsJSON[strings.Index(sessionsJSON, `[{"thread_id"`):len(sessionsJSON)-1], `null`, 1), "", false, false},
		{"trailing", sessionsJSON + ` {"CANARY":true}`, "", false, false},
		{"over bound", strings.Repeat("x", (1<<20)+1), "", false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			binary := filepath.Join(t.TempDir(), "kae")
			r, _ := NewReader(binary, func(ctx context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				calls++
				deadline, ok := ctx.Deadline()
				if !ok || time.Until(deadline) > 5*time.Second || !reflect.DeepEqual(req, runner.ReadRequest{Binary: binary, Dir: filepath.Dir(binary), Args: []string{"sessions", "codex", "--json"}}) {
					t.Error("unbounded or nonfixed session request", req)
				}
				if test.failure {
					return runner.ReadResult{Stdout: []byte(test.raw), ExitCode: 1}, errors.New("CANARY")
				}
				return runner.ReadResult{Stdout: []byte(test.raw), Warning: test.warning}, nil
			})
			got, err := r.sessions(context.Background())
			if calls != 1 || got.State != test.state || (err != nil) != (test.state == "") || err != nil && strings.Contains(err.Error(), "CANARY") {
				t.Fatalf("state=%q error=%v calls=%d", got.State, err, calls)
			}
			if len(got.Sessions) > 0 && (got.Sessions[0].ThreadID == *got.Sessions[0].SessionID || got.Sessions[1].SessionID != nil) {
				t.Fatal("thread and session IDs conflated or synthesized")
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if _, err := r.sessions(ctx); err == nil || calls != 1 {
				t.Fatal("canceled read invoked runner")
			}
		})
	}
}

func TestSessionsExplicitReadAndRetention(t *testing.T) {
	updates := make(chan func(), 4)
	calls := 0
	fail := false
	a := sessionApp(t, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		if len(req.Args) > 0 && req.Args[0] == "sessions" {
			calls++
			if fail {
				return runner.ReadResult{}, errors.New("CANARY")
			}
			return runner.ReadResult{Stdout: []byte(sessionsJSON)}, nil
		}
		return runner.ReadResult{}, errRead
	})
	a.Publish = func(fn func()) { updates <- fn }
	observedAt, _ := time.Parse(time.RFC3339Nano, sessionsObservedAt)
	a.Now = func() time.Time { return observedAt.Add(time.Second) }
	var wait bool
	a.SessionWaitChanged = func(waiting bool) { wait = waiting }
	prefs := CollectionPreferences{Path: filepath.Join(t.TempDir(), "collection.json")}
	if err := prefs.Save(true); err != nil {
		t.Fatal(err)
	}
	a.collectionPrefs = prefs
	a.requestManagement(managementProject)
	a.SetManagementAccount("codex/side")
	a.setProject(filepath.Join(t.TempDir(), "project"))
	a.setSessionTool("claude")
	a.setSessionTool("codex")
	a.applyQuota(quotaSnapshot{ObservedAt: testNow})
	a.readManagement()
	receiveUpdate(t, updates)()
	if calls != 0 || wait {
		t.Fatal("opening, selections, quota snapshot or standard management connected sessions")
	}
	a.readSessions()
	a.readSessions()
	receiveUpdate(t, updates)()
	if calls != 1 || a.sessions == nil || a.sessionStale || a.sessions.Sessions[0].ThreadID != "thread-main" || !wait {
		t.Fatal("explicit read failed or duplicated")
	}
	original := a.sessions
	fail = true
	a.readSessions()
	if !a.managedSessionsStale(original) || wait {
		t.Fatal("loading presented retained observations as fresh")
	}
	receiveUpdate(t, updates)()
	if a.sessions != original || !a.sessionStale || a.sessionState != "unavailable" || a.sessionLoading || wait {
		t.Fatal("failed read replaced successful snapshot or lost stale/error state")
	}
	data, err := os.ReadFile(prefs.Path)
	if err != nil || string(data) != "{\"enabled\":true}\n" {
		t.Fatal("session/auth metadata changed persisted collection preference", err)
	}
	for _, blocked := range []string{"apply", "drain", "tool", "demo", "closed"} {
		a.switchApplying = blocked == "apply"
		a.collectionBusy = blocked == "drain"
		a.SessionTool = "codex"
		if blocked == "tool" {
			a.SessionTool = "claude"
		}
		a.live, a.managementCLI = blocked != "demo", false
		a.closed = blocked == "closed"
		a.readSessions()
		if a.sessionLoading {
			t.Fatal("blocked session request started", blocked)
		}
	}
}

func TestSessionWaitBadgeFreshEvidence(t *testing.T) {
	empty := strings.Replace(sessionsJSON, sessionsJSON[strings.Index(sessionsJSON, `[{"thread_id"`):len(sessionsJSON)-1], `[]`, 1)
	partialInput := strings.ReplaceAll(strings.Replace(sessionsJSON, `"available"`, `"partial"`, 1), "waiting_on_approval", "waiting_on_user_input")
	observedAt, _ := time.Parse(time.RFC3339Nano, sessionsObservedAt)
	for _, test := range []struct {
		name, raw string
		age       time.Duration
		want      bool
	}{
		{"initial age", sessionsJSON, 0, true},
		{"partial input wait", partialInput, time.Second, true},
		{"empty", empty, 0, false},
		{"partial without wait", strings.Replace(empty, `"available"`, `"partial"`, 1), 0, false},
		{"stale", sessionsJSON, time.Minute, false},
		{"future", sessionsJSON, -time.Second, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(test.raw)}, nil
			})
			updates := make(chan func(), 1)
			a.Publish = func(fn func()) { updates <- fn }
			a.Now = func() time.Time { return observedAt.Add(test.age) }
			var wait bool
			a.SessionWaitChanged = func(waiting bool) { wait = waiting }
			a.readSessions()
			receiveUpdate(t, updates)()
			if wait != test.want {
				t.Fatalf("badge visible = %t, want %t", wait, test.want)
			}
			a.setSessionSource(sessionSourceHerdr)
			if wait || a.sessionExpiry != nil {
				t.Fatal("wait remained after source change")
			}
		})
	}
}

func TestManagementDismissalRetainsCompletedSessionObservation(t *testing.T) {
	managedWithoutWaits := strings.ReplaceAll(sessionsJSON, `"waiting_on_approval"`, "")
	for _, tc := range []struct {
		name    string
		raw     string
		dismiss func(*App)
	}{
		{"window hide with managed sessions without waits", managedWithoutWaits, (*App).HideManagement},
		{"window hide with Herdr session", herdrSessionsJSON, (*App).HideManagement},
		{"window close with managed waits", sessionsJSON, (*App).CloseManagementWindow},
		{"minimize or app hide with managed sessions without waits", managedWithoutWaits, (*App).HideSessionPresentation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			updates := make(chan func(), 2)
			calls := 0
			a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				calls++
				return runner.ReadResult{Stdout: []byte(tc.raw)}, nil
			})
			t.Cleanup(a.Close)
			a.Publish = func(fn func()) { updates <- fn }
			var observation struct {
				ObservedAt time.Time `json:"observed_at"`
				Source     string    `json:"source"`
			}
			if err := json.Unmarshal([]byte(tc.raw), &observation); err != nil {
				t.Fatal(err)
			}
			now := observation.ObservedAt.Add(20 * time.Second)
			a.Now = func() time.Time { return now }
			a.herdrCallerPresent, a.herdrExpectedSessionID = true, "main"
			a.setSessionSource(observation.Source)
			a.setManagementSection(managementSessions)
			a.readSessions()
			receiveUpdate(t, updates)()
			tc.dismiss(a)
			view := ui.NewTester(a.ManagementView, 560, 650)
			label := a.sessionObservationLabel(observation.ObservedAt, "01/02 15:04")
			if !view.HasText(label) || view.HasText(a.text("sessionsStale")) || calls != 1 {
				t.Fatal("reopened management lost or marked the completed observation old", view.Texts(), calls)
			}
			now = observation.ObservedAt.Add(sessionWaitFreshness)
			view.Frame()
			if !view.HasText(label) || !view.HasText(a.text("sessionsStale")) || calls != 1 {
				t.Fatal("reopened observation did not age from its original timestamp", view.Texts(), calls)
			}
		})
	}
}

func TestManagementHideCancelsRefreshAndRetainsLastSessionObservation(t *testing.T) {
	updates := make(chan func(), 2)
	started := make(chan struct{})
	canceled := make(chan struct{})
	initialRead := true
	a := sessionApp(t, func(ctx context.Context, _ runner.ReadRequest) (runner.ReadResult, error) {
		if initialRead {
			initialRead = false
			return runner.ReadResult{Stdout: []byte(sessionsJSON)}, nil
		}
		close(started)
		<-ctx.Done()
		close(canceled)
		return runner.ReadResult{}, ctx.Err()
	})
	t.Cleanup(a.Close)
	a.Publish = func(fn func()) { updates <- fn }
	observedAt, _ := time.Parse(time.RFC3339Nano, sessionsObservedAt)
	a.Now = func() time.Time { return observedAt.Add(time.Second) }
	var waiting bool
	a.SessionWaitChanged = func(value bool) { waiting = value }
	a.setManagementSection(managementSessions)
	a.readSessions()
	receiveUpdate(t, updates)()
	original, expiry := a.sessions, a.sessionExpiry
	if original == nil || expiry == nil || !waiting {
		t.Fatal("initial observation or wait indication missing")
	}
	a.readSessions()
	waitSignal(t, started, "refresh did not start")
	a.HideManagement()
	waitSignal(t, canceled, "hiding management did not cancel the refresh")
	receiveUpdate(t, updates)()
	if a.sessions != original || !a.sessions.ObservedAt.Equal(observedAt) || a.sessionExpiry != expiry || a.sessionLoading || a.sessionStale || a.sessionState != "available" || !waiting {
		t.Fatal("canceled refresh changed the last observation, expiry or wait indication")
	}
}

func TestSessionWaitSummaryOpensObservedRows(t *testing.T) {
	var sessionReads atomic.Int32
	longProject := strings.Repeat("long-project-", 30)
	var report sessionReport
	if err := json.Unmarshal([]byte(sessionsJSON), &report); err != nil {
		t.Fatal(err)
	}
	dir := "/fixture/" + longProject
	report.Sessions[0].CWD = &dir
	report.Sessions = append(report.Sessions, sessionRow{
		ThreadID: "thread-side", Status: "active", ActiveFlags: []string{"waiting_on_user_input"},
	})
	report.Sessions = append(report.Sessions, sessionRow{
		ThreadID: "thread-observed-abcdef123456", Status: "active", ActiveFlags: []string{"waiting_on_approval", "waiting_on_user_input"},
	}, sessionRow{
		ThreadID: "thread-overflow", Status: "active", ActiveFlags: []string{"waiting_on_user_input"},
	})
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	a := sessionApp(t, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		if len(req.Args) == 0 || req.Args[0] != "sessions" {
			return runner.ReadResult{}, errRead
		}
		sessionReads.Add(1)
		return runner.ReadResult{Stdout: raw}, nil
	})
	defer a.Close()
	observedAt, _ := time.Parse(time.RFC3339Nano, sessionsObservedAt)
	now := observedAt
	a.Now = func() time.Time { return now }
	updates := make(chan func(), 4)
	a.Publish = func(fn func()) { updates <- fn }
	opens := 0
	a.Manage = func() { opens++ }
	a.ReturnOverview = func() {
		a.HideManagement()
		a.RestoreManagementFocus()
	}
	a.Project = t.TempDir()
	scope := a.managementScope()
	a.management = &managementResult{Scope: scope, PlacesState: "available"}
	a.setManagementSection(managementProject)
	a.readSessions()
	receiveUpdate(t, updates)()
	panel := ui.NewTester(a.View, 360, 400)
	label := fmt.Sprintf(a.text("sessionWaitSummary"), 4)
	shortTime := a.text("observed") + " " + observedAt.Local().Format("01/02 15:04")
	exactTime := a.text("observed") + " " + observedAt.Local().Format("2006-01-02 15:04:05.999999999")
	if node, ok := panel.Access(shortTime); !ok || node.Description != exactTime {
		t.Fatalf("compact wait summary omitted observation time: %v %+v, want %q", ok, node, exactTime)
	}
	_, firstVisible := panel.AccessByRole(ui.RoleButton, longProject+(testSeparator(a.Japanese)+"Waiting for approval"+testSeparator(a.Japanese)+"thread-main"))
	secondID, secondVisible := panel.Find("thread-side")
	project, projectVisible := panel.Find(longProject)
	approval, approvalVisible := panel.Find("Approval")
	input, inputVisible := panel.Find("Input")
	_, overflowVisible := panel.AccessByRole(ui.RoleButton, "thread-overflow")
	if !firstVisible || !secondVisible || !projectVisible || panel.HasText("thread-alt") || overflowVisible ||
		secondID.W == 0 || project.W == 0 || secondID.Y <= project.Y {
		t.Fatal("compact wait summary did not identify the affected session")
	}
	if !approvalVisible || !inputVisible || approval.X < project.X+project.W || input.Y <= approval.Y {
		t.Fatal("compact wait summary did not identify the reason for each session")
	}
	for _, width := range []int{360, 450} {
		a.Japanese = true
		ja := ui.NewTesterWith(a.View, width, 500, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5, HighContrast: width == 360}})
		both, found := ja.AccessByRole(ui.RoleButton, "thread-observed-abcdef123456")
		if !found || !both.Focusable || both.Description != "承認待ち、ユーザーの入力待ち" || !ja.HasText("承認待ち、入力待ち") || !ja.HasText("abcdef123456") {
			t.Fatalf("%dpx: combined waiting reasons missing from accessibility tree: %+v", width, both)
		}
		writeTestPNG(t, os.Getenv("KAE_WAIT_RENDER_DIR"), fmt.Sprintf("wait-ja-%d", width), ja.Image())
	}
	otherDir := "/other/" + longProject + "feature-two"
	a.sessions.Sessions[2].CWD = &otherDir
	panel.Frame()
	id, hasID := panel.Find("thread-main")
	if !hasID || id.X <= project.X || id.W == 0 {
		t.Fatal("projects with a common clipped prefix need an ID after the project")
	}
	a.sessions.Sessions[2].CWD = nil
	a.sessions.Sessions[3].CWD = &otherDir
	ja := ui.NewTesterWith(a.View, 360, 500, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5, HighContrast: true}})
	for _, text := range []string{filepath.Base(otherDir), "abcdef123456", "承認待ち、入力待ち"} {
		if bounds, visible := ja.Find(text); !visible || bounds.W <= 0 {
			t.Fatalf("360px named wait row does not show %q", text)
		}
	}
	a.sessions.Sessions[3].CWD = nil
	a.Japanese = false
	a.listScroll.Y = a.listScroll.MaxY
	panel.Frame()
	scroll, account := a.listScroll.Y, a.selected
	if scroll == 0 {
		t.Fatal("expected a scrollable account list")
	}
	if _, ok := panel.AccessByRole(ui.RoleDisclosure, a.text("reloginAction")); !ok {
		t.Fatal("expected a manual re-login key before the wait summary")
	}
	for i := 0; i < 13 && !panel.Focused(label); i++ {
		panel.Key(0, ui.KeyTab)
	}
	if !panel.Focused(label) {
		t.Fatal("compact wait summary was not keyboard focusable")
	}
	panel.Key(0, ui.KeyTab)
	panel.Key(0, ui.KeyTab)
	if !panel.Focused("thread-side") {
		t.Fatal("second waiting row was not reachable by Tab")
	}
	a.sessionFilter = "thread-main"
	panel.Key(0, ui.KeyEnter)
	// The entry opens the account selected in Overview; the tool and project
	// the observation belongs to stay.
	opened := a.managementScope()
	if opens != 1 || a.sessionLoading || sessionReads.Load() != 1 || a.managementSection != managementSessions ||
		opened.Tool != scope.Tool || opened.Project != scope.Project || a.ManagementAccount != a.selected {
		t.Fatal("waiting row triggered a read, changed observation scope or missed the session section")
	}
	management := ui.NewTester(a.ManagementView, 450, 900)
	if !management.Focused(a.text("sessionDetailBack")) || a.sessionDetail.threadID != "thread-side" || management.HasText(a.text("sessionsRead")) {
		t.Fatal("waiting row did not open that session's detail")
	}
	management.Key(0, ui.KeyEscape)
	if a.sessionFilter != "" || !management.Focused(a.text("sessionCWDUnknown")+" / thread-side") {
		t.Fatal("retained filter hid the exact row when returning from a waiting session")
	}
	if err := management.Click(a.text("managementOverview")); err != nil {
		t.Fatal(err)
	}
	panel.Frame()
	if !panel.Focused("thread-side") || a.listScroll.Y != scroll || a.selected != account || a.sessionSource != sessionSourceManaged {
		t.Fatalf("return: row focused %v, focus target %q, scroll %v (want %v), account %q (want %q), source %q",
			panel.Focused("thread-side"), a.focusTarget, a.listScroll.Y, scroll, a.selected, account, a.sessionSource)
	}
	a.sessionFilter = "missing"
	if !a.FocusSessionWaitSummary() {
		t.Fatal("shortcut could not target a fresh waiting count")
	}
	panel.Frame()
	if current := a.managementScope(); !panel.Focused(label) || opens != 1 || a.sessionLoading || sessionReads.Load() != 1 || a.selected != account ||
		current.Tool != scope.Tool || current.Project != scope.Project {
		t.Fatalf("shortcut: count focused %v, focus target %q, opens %d, session reads %d, loading %v, account %q (want %q), scope %+v (want %+v)",
			panel.Focused(label), a.focusTarget, opens, sessionReads.Load(), a.sessionLoading, a.selected, account, current, scope)
	}
	panel.Key(0, ui.KeyEnter)
	management.Frame()
	if current := a.managementScope(); opens != 2 || a.sessionLoading || sessionReads.Load() != 1 || current.Tool != scope.Tool || current.Project != scope.Project {
		t.Fatal("count triggered a read, changed observation scope or missed the session section")
	}
	if a.sessionFilter != "" || !management.Focused(a.sessionActionsLabel()) || !management.HasText(a.text("sessionFlag:waiting_on_approval")) || !management.HasText("thread-main") {
		t.Fatal("route did not focus the observed session section")
	}
	if row, ok := management.AccessByRole(ui.RoleButton, a.text("sessionCWDUnknown")+" / ead-overflow"); !ok || !strings.Contains(row.Description, "thread-overflow") {
		t.Fatal("count route lost the waiting session beyond the three-row preview")
	}
	a.ReturnOverview()
	panel.Frame()
	if !panel.Focused(label) || a.freshSessionWaitCount(now) != 4 {
		t.Fatal("return lost the settled wait or its focus before expiry")
	}
	if err := panel.Click(longProject + (testSeparator(a.Japanese) + "Waiting for approval" + testSeparator(a.Japanese) + "thread-main")); err != nil {
		t.Fatal(err)
	}
	management.Frame()
	if a.sessionDetail.threadID != "thread-main" {
		t.Fatal("pointer activation missed the first waiting row")
	}
	now = observedAt.Add(time.Minute)
	a.ReturnOverview()
	panel.Frame()
	management.Frame()
	if node, ok := management.Access(shortTime); !ok || node.Description != exactTime || panel.HasText(label) || !panel.Focused(a.text("sessionsAction")) || !management.HasText(a.text("sessionsStale")) || management.HasText(a.text("sessionFlag:waiting_on_approval")) {
		t.Fatal("expiry hid the observation time or presented a historical wait as current")
	}
}

func TestSessionWaitShortcutDrawsFocusRing(t *testing.T) {
	a := sessionApp(t, nil)
	a.SessionTool = "codex"
	opens := 0
	a.Manage = func() { opens++ }
	var report sessionReport
	if err := json.Unmarshal([]byte(sessionsJSON), &report); err != nil {
		t.Fatal(err)
	}
	a.Now = func() time.Time { return report.ObservedAt }
	a.sessions = &report
	var theme *ui.Theme
	panel := ui.NewTester(func(c *ui.Context) {
		a.View(c)
		theme = c.Theme()
	}, 450, 500)
	label := fmt.Sprintf(a.text("sessionWaitSummary"), 1)
	ring := color.RGBA{R: theme.Focus.R, G: theme.Focus.G, B: theme.Focus.B, A: theme.Focus.A}
	checkRing := func(when string, want bool) {
		t.Helper()
		button, ok := panel.AccessByRole(ui.RoleButton, label)
		if !ok {
			t.Fatalf("%s: wait count is missing", when)
		}
		x, y := int(button.Bounds.X+button.Bounds.W/4), int(button.Bounds.Y-theme.FocusRingOffset-theme.FocusRingWidth/2)
		if got := panel.Image().RGBAAt(x, y); (got == ring) != want {
			t.Fatalf("%s: wait count focus ring visible = %v, want %v (pixel %v)", when, got == ring, want, got)
		}
	}
	shortcut := func() {
		t.Helper()
		if !a.FocusSessionWaitSummary() {
			t.Fatal("shortcut could not target the fresh wait count")
		}
		panel.Frame()
		if !panel.Focused(label) {
			t.Fatal("shortcut did not focus the fresh wait count")
		}
		checkRing("after shortcut", true)
	}
	checkRing("initial frame", false)
	shortcut()
	if err := panel.Click(label); err != nil {
		t.Fatal(err)
	}
	checkRing("after pointer activation", false)
	if opens != 1 {
		t.Fatalf("pointer activation opened management %d times, want 1", opens)
	}
	shortcut()
	panel.SetFocused(false)
	panel.SetFocused(true)
	checkRing("after losing and regaining window focus", false)
	shortcut()
	a.HideOverview()
	panel.Frame()
	checkRing("after hide", false)
	shortcut()
	a.sessionLoading = true
	panel.Frame()
	checkRing("while session observation is refreshing", false)
}

func TestShortcutLeavesFocusAloneWithoutAnActionableWait(t *testing.T) {
	for _, test := range []struct {
		name string
		set  func(*App)
	}{
		{"no observation", func(a *App) { a.sessions = nil }},
		{"no wait", func(a *App) { a.sessions.Sessions[0].ActiveFlags = nil }},
		{"expired", func(a *App) { a.sessions.ObservedAt = a.Now().Add(-sessionWaitFreshness) }},
		{"refreshing", func(a *App) { a.sessionLoading = true }},
		{"applying", func(a *App) { a.switchApplying = true }},
		{"collection drain", func(a *App) { a.collectionBusy = true }},
		{"quick switch review", func(a *App) { a.quickSwitchOpen = true }},
		{"no management window", func(a *App) { a.Manage = nil }},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := testApp()
			a.live, a.SessionTool = true, "codex"
			a.Manage = func() { t.Error("shortcut opened management") }
			a.focusTarget = "sessions-open"
			a.sessions = &sessionReport{ObservedAt: a.Now(), Sessions: []sessionRow{
				{ThreadID: "thread-main", Status: "active", ActiveFlags: []string{"waiting_on_approval"}},
			}}
			test.set(a)
			if a.FocusSessionWaitSummary() || a.focusTarget != "sessions-open" {
				t.Fatal("shortcut took focus from the current control")
			}
		})
	}
}

func TestSessionWaitRowRejectsOutdatedTarget(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*App)
	}{
		{"generation changed", func(a *App) { a.sessionGeneration++ }},
		{"report replaced with same thread and time", func(a *App) { report := *a.sessions; a.sessions = &report }},
		{"thread replaced with another wait", func(a *App) { a.sessions.Sessions[0].ThreadID = "thread-side" }},
		{"expired", func(a *App) { a.Now = func() time.Time { return a.sessions.ObservedAt.Add(sessionWaitFreshness) } }},
		{"switch applying", func(a *App) { a.switchApplying = true }},
		{"collection busy", func(a *App) { a.collectionBusy = true }},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := sessionApp(t, nil)
			a.Now = func() time.Time { return testNow }
			a.Manage = func() { t.Fatal("stale or blocked activation opened management") }
			a.sessions = &sessionReport{ObservedAt: testNow, State: "available", Sessions: []sessionRow{{
				ThreadID: "thread-main", Status: "active", ActiveFlags: []string{"waiting_on_approval"},
			}}}
			a.setManagementSection(managementProject)
			report, generation := a.sessions, a.sessionGeneration
			test.change(a)
			a.openSessionWaitRow("thread-main", report, generation)
			if a.managementSection != managementProject || a.managementOrigin != "" || a.sessionDetail != (sessionIdentity{}) {
				t.Fatal("stale or blocked activation changed navigation")
			}
		})
	}
}

func TestSessionObservationExpiryPublishesAndRejectsSupersededTimer(t *testing.T) {
	for _, superseded := range []bool{false, true} {
		t.Run(fmt.Sprintf("superseded=%t", superseded), func(t *testing.T) {
			a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(sessionsJSON)}, nil
			})
			defer a.Close()
			observedAt, _ := time.Parse(time.RFC3339Nano, sessionsObservedAt)
			a.Now = func() time.Time { return observedAt.Add(time.Minute - 20*time.Millisecond) }
			updates := make(chan func(), 1)
			a.Publish = func(fn func()) { updates <- fn }
			var states []bool
			a.SessionWaitChanged = func(waiting bool) { states = append(states, waiting) }
			a.readSessions()
			receiveUpdate(t, updates)()
			if a.sessionExpiry == nil || !reflect.DeepEqual(states, []bool{false, true}) {
				t.Fatal("fresh observation did not start the expiry timer")
			}
			expired := receiveUpdate(t, updates)
			if superseded {
				a.setSessionSource(sessionSourceHerdr)
			}
			expired()
			if a.sessionExpiry != nil || !reflect.DeepEqual(states, []bool{false, true, false}) {
				t.Fatal("expiry retained the badge or published across a source change", states)
			}
			if !superseded && (!a.sessionStale || a.sessions == nil || !a.sessions.ObservedAt.Equal(observedAt)) {
				t.Fatal("expiry lost the observation instead of marking it stale")
			}
		})
	}
}

func TestSessionLifetimeRejectsLateCallbacks(t *testing.T) {
	for _, change := range []string{"account", "inventory", "project", "tool", "demo", "close", "apply", "source"} {
		t.Run(change, func(t *testing.T) {
			updates := make(chan func(), 4)
			a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(sessionsJSON)}, nil
			})
			a.Publish = func(fn func()) { updates <- fn }
			observedAt, _ := time.Parse(time.RFC3339Nano, sessionsObservedAt)
			a.Now = func() time.Time { return observedAt }
			var wait bool
			a.SessionWaitChanged = func(waiting bool) { wait = waiting }
			a.readSessions()
			late := receiveUpdate(t, updates)
			switch change {
			case "source":
				a.setSessionSource(sessionSourceHerdr)
			case "account":
				a.SetManagementAccount("codex/side")
			case "inventory":
				// A listing without the selected account clears it.
				remaining := slices.DeleteFunc(slices.Clone(a.Accounts), func(row Account) bool { return row.key() == a.ManagementAccount })
				a.applyAccountInventory(accountResult{accounts: remaining}, observedAt)
				a.reconcileManagementAccount()
			case "project":
				a.setProject(t.TempDir())
			case "tool":
				a.setSessionTool("claude")
			case "demo":
				a.refresh(false)
				receiveUpdate(t, updates)()
			case "close":
				a.Close()
			case "apply":
				a.Switcher, _ = NewSwitcher(a.Reader.binary, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
					return runner.ReadResult{}, errRead
				})
				target, _ := a.switchTarget()
				a.switchPlan = &switchOutcome{Target: target, Confirmed: true}
				a.applySwitch()
				receiveUpdate(t, updates)()
			}
			late()
			if change == "account" || change == "inventory" {
				// The list does not depend on the selected account: the read
				// completes, leaving nothing loading.
				if a.sessions == nil || a.sessionLoading || a.sessionCancel != nil {
					t.Fatal("an account choice left the session read loading or dropped its result")
				}
				return
			}
			if a.sessions != nil || a.sessionLoading || wait {
				t.Fatal("late callback crossed request/source/Apply/Close generation")
			}
		})
	}
}

func TestSessionCloseDrainsBeforeSynchronousPublisher(t *testing.T) {
	started, finished, published := make(chan struct{}), make(chan struct{}), make(chan func())
	a := sessionApp(t, func(ctx context.Context, _ runner.ReadRequest) (runner.ReadResult, error) {
		close(started)
		<-ctx.Done()
		close(finished)
		return runner.ReadResult{}, ctx.Err()
	})
	a.Publish = func(fn func()) { published <- fn }
	a.readSessions()
	<-started
	closed := make(chan struct{})
	go func() { a.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("Close waited for synchronous publisher")
	}
	select {
	case <-finished:
	default:
		t.Fatal("Close returned before session IO drained")
	}
	receiveUpdate(t, published)()
	if a.sessions != nil {
		t.Fatal("closed callback changed observation")
	}
}

func TestSessionApplyWaitsForCanceledReadIO(t *testing.T) {
	started, canceled, release, applied := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	updates := make(chan func(), 4)
	a := sessionApp(t, func(ctx context.Context, _ runner.ReadRequest) (runner.ReadResult, error) {
		close(started)
		<-ctx.Done()
		close(canceled)
		<-release
		return runner.ReadResult{}, ctx.Err()
	})
	a.Publish = func(fn func()) { updates <- fn }
	a.Switcher, _ = NewSwitcher(a.Reader.binary, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		close(applied)
		return runner.ReadResult{}, errRead
	})
	a.readSessions()
	waitSignal(t, started, "session read did not start")
	target, _ := a.switchTarget()
	a.switchPlan = &switchOutcome{Target: target, Confirmed: true}
	a.applySwitch()
	waitSignal(t, canceled, "Apply did not cancel session read")
	select {
	case <-applied:
		t.Fatal("Apply ran before session IO drained")
	default:
	}
	a.readSessions()
	if !a.switchApplying || !a.sessionRequestBusy() || a.sessionLoading {
		t.Fatal("draining session read allowed a second request or canceled Apply")
	}
	close(release)
	waitSignal(t, applied, "Apply did not run after session IO drained")
	receiveUpdate(t, updates)()
	receiveUpdate(t, updates)()
	if a.switchApplying || a.sessions != nil {
		t.Fatal("late canceled read crossed Apply or blocked terminal result")
	}
}

func TestSessionEmptyAndFailedObservationsStayDistinct(t *testing.T) {
	for _, state := range []string{"available", "partial", "unavailable", "unsupported"} {
		t.Run(state, func(t *testing.T) {
			raw := fmt.Sprintf(`{"schema_version":1,"tool":"codex","source":"managed_server","scope":"real_home_managed","state":%q,"observed_at":"2026-11-17T01:02:03Z","actual_auth":"unknown","truncated":false,"sessions":[]}`, state)
			a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(raw)}, nil
			})
			observedAt, _ := time.Parse(time.RFC3339Nano, sessionsObservedAt)
			a.Now = func() time.Time { return observedAt }
			updates := make(chan func(), 1)
			a.Publish = func(fn func()) { updates <- fn }
			a.readSessions()
			receiveUpdate(t, updates)()
			a.setManagementSection(managementSessions)
			tt := ui.NewTester(a.ManagementView, 450, 1800)
			label := "sessions:" + state
			if state == "unavailable" {
				label = "sessionFailed:managed_server"
			}
			if !tt.HasText(a.text(label)) || tt.HasText(a.text("sessionsEmpty")) != (state == "available") {
				t.Fatal("unavailable/partial/unsupported was presented as no sessions", tt.Texts())
			}
			if state == "unavailable" || state == "unsupported" {
				original := &sessionReport{ObservedAt: testNow, State: "available", Truncated: new(bool), Sessions: []sessionRow{{ThreadID: "thread-main", Status: "idle", ActiveFlags: []string{}}}}
				a.sessions = original
				a.readSessions()
				receiveUpdate(t, updates)()
				if a.sessions != original || !a.sessionStale || a.sessionState != state {
					t.Fatal("unavailable/unsupported erased original successful observation")
				}
			}
			a.setSessionTool("claude")
			tt.Frame()
			if tt.HasText(a.sessionActionsLabel()) || tt.HasText(a.text("sessionsPointsTitle")) {
				t.Fatal("Codex session section appeared for another tool")
			}
		})
	}
}

func TestSessionManagementViews(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		for _, dark := range []bool{false, true} {
			for _, width := range []int{360, 450} {
				a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
					t.Error("synthetic rendering connected sessions")
					return runner.ReadResult{}, errRead
				})
				a.Japanese = japanese
				a.sessions = &sessionReport{ObservedAt: testNow, State: "partial", Truncated: new(bool), Sessions: []sessionRow{{ThreadID: strings.Repeat("thread-", 18), SessionID: new(string), Status: "active", ActiveFlags: []string{"waiting_on_user_input"}, CWD: new(string)}}}
				*a.sessions.Sessions[0].SessionID = "session-side"
				*a.sessions.Sessions[0].CWD = "/fixture/side-project/a-long-directory-name/a-second-long-directory-name"
				a.sessionState = "partial"
				a.setManagementSection(managementSessions)
				view := func(c *ui.Context) {
					ui.Column(c).Fill().Children(func() {
						ui.Text(c, "Synthetic / 架空データ").Padding(8)
						ui.Box(c).Grow(1).FillWidth().Children(func() { a.ManagementView(c) })
					})
				}
				tt := ui.NewTesterWith(view, width, 1800, ui.TesterOptions{Dark: dark})
				if err := tt.Click(a.sessionActionsLabel()); err != nil {
					t.Fatal(err)
				}
				for _, text := range []string{a.text("sessionsRead"), a.text("sessionsScopeShort"), a.text("sessionsConnectionWarning"), a.text("sessions:partial"), a.text("sessionFlag:waiting_on_user_input")} {
					if !tt.HasText(text) {
						t.Fatal("management session evidence missing", text)
					}
				}
				for _, key := range []string{"sessionsSource:managed_server", "sessionsSource:herdr", "sessionsRead"} {
					button, ok := tt.AccessByRole(ui.RoleButton, a.text(key))
					if !ok || !button.Focusable || button.Checked != (key == "sessionsSource:managed_server") || button.Bounds.X < 0 || button.Bounds.X+button.Bounds.W > float32(width)+1 {
						t.Fatalf("%s is not a visible session control with the expected selection: %+v", key, button)
					}
				}
				writeTestPNG(t, os.Getenv("KAE_SESSIONS_RENDER_DIR"), fmt.Sprintf("sessions-ja%v-dark%v-%d", japanese, dark, width), tt.Image())
				for _, key := range []string{"sessionsScope", "sessionsContextNote", "sessionsConnection"} {
					if tt.HasText(a.text(key)) {
						t.Fatal("collapsed source details still shown", key)
					}
				}
				if err := tt.Click(a.text("sessionsSourceDetails")); err != nil {
					t.Fatal(err)
				}
				for _, key := range []string{"sessionsScope", "sessionsContextNote", "sessionsConnection"} {
					if !tt.HasText(a.text(key)) {
						t.Fatal("expanded source details missing", key)
					}
				}
				if err := tt.Click("a-second-long-directory-name / read-thread-"); err != nil {
					t.Fatal(err)
				}
				if err := tt.Click(a.text("sessionIdentifiers")); err != nil {
					t.Fatal(err)
				}
				if !tt.HasText(a.text("sessionTreeID") + ": session-side") {
					t.Fatal("missing session-tree ID")
				}
				writeTestPNG(t, os.Getenv("KAE_SESSIONS_RENDER_DIR"), fmt.Sprintf("session-detail-ja%v-dark%v-%d", japanese, dark, width), tt.Image())
				for _, text := range []string{a.text("threadID") + ": " + a.sessions.Sessions[0].ThreadID, a.text("sessionCWD") + ": " + *a.sessions.Sessions[0].CWD} {
					bounds, ok := tt.Find(text)
					if !ok || bounds.X < 0 || bounds.X+bounds.W > float32(width)+1 || bounds.H < 20 {
						t.Fatalf("long observation text did not wrap at %d: %+v", width, bounds)
					}
				}
			}
		}
	}
}

func TestSessionReadWarningAndDisclosureAtLargeText(t *testing.T) {
	a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{}, errRead
	})
	a.Publish = func(func()) {}
	a.Japanese = true
	a.setManagementSection(managementSessions)
	tt := ui.NewTesterWith(a.ManagementView, 360, 560, ui.TesterOptions{
		Preferences: ui.Preferences{TextScale: 1.5, HighContrast: true, ReduceMotion: true},
	})
	warning := a.text("sessionsConnectionWarning")
	button, ok := tt.AccessByRole(ui.RoleButton, a.text("sessionsRead"))
	notice, visible := tt.Find(warning)
	if !ok || !visible || !button.Focusable || button.Disabled || !strings.Contains(button.Description, warning) ||
		notice.Y+notice.H > button.Bounds.Y || button.Bounds.Y+button.Bounds.H >= 560 {
		t.Fatalf("managed warning and read action are not visible in order: notice %+v, button %+v", notice, button)
	}
	label := a.text("sessionsSourceDetails")
	for i := 0; i < 12 && !tt.Focused(label); i++ {
		tt.Key(0, ui.KeyTab)
	}
	disclosure, ok := tt.AccessByRole(ui.RoleDisclosure, label)
	if !ok || !disclosure.Focusable || disclosure.Expanded || !tt.Focused(label) {
		t.Fatal("collapsed source details are not keyboard reachable", disclosure)
	}
	tt.Key(0, ui.KeySpace)
	disclosure, ok = tt.AccessByRole(ui.RoleDisclosure, label)
	if !ok || !disclosure.Expanded || !tt.Focused(label) {
		t.Fatal("keyboard disclosure did not expand and retain focus", disclosure)
	}
	if a.sessionLoading {
		t.Fatal("navigation issued a session read")
	}
}

func TestManagedSessionRelationshipsUseTheSelectedObservation(t *testing.T) {
	raw := strings.Replace(sessionsJSON, `"thread_id":"thread-alt"`, `"thread_id":"thread-alt","parent_thread_id":"thread-main","cwd":"/fixture/side-project/imports"`, 1)
	raw = strings.Replace(raw, `"status":"not_loaded","active_flags":[]}]`, `"status":"active","active_flags":["waiting_on_user_input"]},{"thread_id":"thread-grandchild","parent_thread_id":"thread-alt","status":"system_error","active_flags":[]},{"thread_id":"thread-unrelated","session_id":"session-side","status":"active","active_flags":["waiting_on_approval"]}]`, 1)
	updates := make(chan func(), 2)
	reads := 0
	a := sessionApp(t, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		reads++
		if !reflect.DeepEqual(req.Args, []string{"sessions", "codex", "--json"}) {
			t.Error("unexpected CLI request", req.Args)
		}
		return runner.ReadResult{Stdout: []byte(raw)}, nil
	})
	a.Publish = func(fn func()) { updates <- fn }
	observed, _ := time.Parse(time.RFC3339Nano, sessionsObservedAt)
	now := observed.Add(time.Second)
	a.Now = func() time.Time { return now }
	a.setManagementSection(managementSessions)
	a.readSessions()
	select {
	case publish := <-updates:
		publish()
	case <-time.After(3 * time.Second):
		t.Fatal("missing synthetic report")
	}
	t.Cleanup(a.invalidateSessions)

	view := ui.NewTester(a.ManagementView, 450, 900)
	view.Frame()
	parentRow, parentShown := view.AccessByRole(ui.RoleButton, "side-project / thread-main")
	if !parentShown || !strings.Contains(parentRow.Description, "Direct children (1)") {
		t.Fatalf("parent did not announce its direct child: %+v", parentRow)
	}
	a.sessionFilter = "imports"
	a.Japanese = true
	view.Frame()
	childRow, childShown := view.AccessByRole(ui.RoleButton, "imports / thread-alt")
	const relation = "サブエージェント、直属の子（1 件）"
	if !childShown || !strings.Contains(childRow.Description, relation) || !view.HasText(relation) {
		t.Fatalf("filtered row lost its observed relationship: %+v", childRow)
	}
	if _, shown := view.AccessByRole(ui.RoleButton, "side-project / thread-main"); shown {
		t.Fatal("filter unexpectedly kept the nonmatching parent row")
	}
	a.sessionFilter = ""
	a.Japanese = false
	root := sessionIdentity{threadID: "thread-main"}
	a.openSessionDetail(root)
	view.Frame()
	section := "Subagents (1)"
	waitingSection := section + testSeparator(a.Japanese) + "Waiting (1)"
	child := "Open subagent thread-alt"
	childRole := a.text("sessionSubagentRole")
	disclosure, shown := view.AccessByRole(ui.RoleDisclosure, waitingSection)
	if !shown || !disclosure.Focusable || disclosure.Expanded || view.HasText(child) {
		t.Fatalf("subagents not collapsed: %+v", disclosure)
	}
	if err := view.Click(waitingSection); err != nil {
		t.Fatal(err)
	}
	observationLabel := a.text("observed") + " " + observed.Local().Format("01/02 15:04")
	childNode, found := view.AccessByRole(ui.RoleButton, child)
	expectedChildDescription := ("Waiting for user input" + testSeparator(a.Japanese) + "Active" + testSeparator(a.Japanese) + "Observed ") + observed.Local().Format("2006-01-02 15:04:05.999999999") + testSeparator(a.Japanese) + "/fixture/side-project/imports"
	if a.sessionDetail.threadID != "thread-main" || !view.HasText(a.text("sessionFlag:waiting_on_user_input")) ||
		!view.HasText(observationLabel) || !view.HasText("imports") || !found || childNode.Description != expectedChildDescription || view.HasText("thread-unrelated") {
		t.Fatal("child metadata did not retain parent, status, time and exact membership")
	}
	if err := view.Click(child); err != nil {
		t.Fatal(err)
	}
	if a.sessionDetail.threadID != "thread-alt" || view.HasText(a.text("sessionActivityOpen")) {
		t.Fatal("child did not open ordinary metadata details")
	}
	if _, ok := view.AccessByRole(ui.RoleText, childRole); !ok {
		t.Fatal("child detail did not identify the verified subagent beside its project")
	}
	childThread := a.text("threadID") + ": thread-alt"
	if view.HasText(childThread) || view.HasText(childRole+testSeparator(a.Japanese)+"thread-alt") {
		t.Fatal("child exposed its full identifier before opening Session identifiers")
	}
	if err := view.Click(a.text("sessionIdentifiers")); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if _, ok := view.AccessByRole(ui.RoleText, childThread); !ok {
		t.Fatal("the expanded identifiers did not expose the child's full thread ID")
	}
	if err := view.Click(a.text("sessionIdentifiers")); err != nil {
		t.Fatal(err)
	}
	if login, ok := view.AccessByRole(ui.RoleText, a.text("sessionLoginUnknown")); !ok || login.Description != "The actual login of each session is unknown. IDs, activity and working directory do not establish an account. · Session context is separate from subscription quota." {
		t.Fatalf("login guidance must appear once: %+v", login)
	}
	parentAction, ok := view.AccessByRole(ui.RoleButton, a.text("sessionParent"))
	if !ok || parentAction.Description != ("side-project"+testSeparator(a.Japanese)+"Thread ID: thread-main") {
		t.Fatalf("parent action does not identify its exact destination: %+v", parentAction)
	}
	if err := view.Click(section); err != nil {
		t.Fatal(err)
	}
	if err := view.Click("Open subagent thread-grandchild"); err != nil {
		t.Fatal(err)
	}
	if !view.HasText(a.text("sessionStatus:system_error")) {
		t.Fatal("nested child did not preserve its own observed status")
	}
	for _, edge := range []struct{ parent, child string }{
		{"thread-alt", "thread-grandchild"}, {"thread-main", "thread-alt"},
	} {
		if err := view.Click(a.text("sessionParent")); err != nil {
			t.Fatal(err)
		}
		if a.sessionDetail.threadID != edge.parent {
			t.Fatal("parent was not reachable from the selected child")
		}
		if !view.Focused("Open subagent " + edge.child) {
			t.Fatal("returning to a parent did not restore its child action", view.Texts())
		}
	}
	report, generation := a.sessions, a.sessionGeneration
	now = observed.Add(sessionWaitFreshness)
	view.Frame()
	button, ok := view.AccessByRole(ui.RoleButton, child)
	if !ok || !button.Disabled || !view.HasText(a.text("sessionsStale")) || !view.HasText(observationLabel) {
		t.Fatalf("expired relationship retained a fresh action or lost its time: %+v", button)
	}
	if _, ok := view.AccessByRole(ui.RoleDisclosure, section); !ok || view.HasText(waitingSection) ||
		strings.Contains(button.Description, "Waiting for user input") {
		t.Fatal("expired child observation was advertised as currently waiting")
	}
	a.openRelatedManagedSession(root, "thread-alt", report, generation)
	if a.sessionDetail != root || reads != 1 {
		t.Fatal("relationship navigation reopened an expired observation or issued another read")
	}
	now = observed.Add(time.Second)
	a.sessionFilter = "thread-main"
	view.Frame()
	if err := view.Click(child); err != nil {
		t.Fatal(err)
	}
	view.Key(0, ui.KeyEscape)
	if a.sessionFilter != "thread-main" || !view.Focused("side-project / thread-main") || a.sessionDetail != (sessionIdentity{}) {
		t.Fatal("returning from a child did not restore the filtered parent row")
	}

	a.Manage = func() {}
	a.openSessionWaitRow("thread-main", a.sessions, a.sessionGeneration)
	for _, control := range []string{waitingSection, child} {
		view.Frame()
		if err := view.Click(control); err != nil {
			t.Fatal(err)
		}
	}
	if a.revealSessionKey != root.key() {
		t.Fatal("opening a child lost the waiting row's reveal request")
	}
	if err := view.Click(a.text("sessionDetailBack")); err != nil {
		t.Fatal(err)
	}
	if !view.Focused("side-project / thread-main") || reads != 1 {
		t.Fatal("returning from a child did not reveal the waiting row")
	}

	// The originating child can be below the viewport in a dense parent detail.
	var siblings []sessionRow
	for i := range 8 {
		siblings = append(siblings, sessionRow{ThreadID: fmt.Sprintf("thread-sibling-%d", i), ParentThreadID: root.threadID, Status: "idle"})
	}
	a.sessions.Sessions = append(siblings, a.sessions.Sessions...)
	a.openSessionDetail(sessionIdentity{threadID: "thread-alt"})
	narrow := ui.NewTester(a.ManagementView, 360, 500)
	if err := narrow.Click(a.text("sessionParent")); err != nil {
		t.Fatal(err)
	}
	action, found := narrow.AccessByRole(ui.RoleButton, child)
	if !found || !action.Focused || action.Offscreen {
		t.Fatalf("returning to a long child list hid the focused child: %+v", action)
	}
}

func TestManagedSubagentsWithoutDirectoryKeepDistinctVisibleIDs(t *testing.T) {
	const first = "thread-00000000000000000000-aa1-deadbeefcafe"
	const second = "thread-00000000000000000000-bb2-deadbeefcafe"
	a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("relationship navigation requested another CLI read")
		return runner.ReadResult{}, nil
	})
	a.Japanese = true
	a.setManagementSection(managementSessions)
	a.sessions = &sessionReport{State: "available", ObservedAt: a.Now(), Truncated: new(bool), Sessions: []sessionRow{
		{ThreadID: "thread-main", Status: "idle"},
		{ThreadID: first, ParentThreadID: "thread-main", Status: "idle"},
		{ThreadID: second, ParentThreadID: "thread-main", Status: "idle"},
	}}
	view := ui.NewTesterWith(a.ManagementView, 360, 500, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
	for _, child := range []struct{ id, label string }{{first, "1-deadbeefcafe"}, {second, "2-deadbeefcafe"}} {
		row, ok := view.AccessByRole(ui.RoleButton, child.label)
		if !ok || !view.HasText(child.label) || !strings.Contains(row.Description, child.id) || !strings.Contains(row.Description, a.text("sessionSubagentRole")) {
			t.Fatalf("child list row %q lost its distinct short or complete identity: %+v", child.label, row)
		}
	}
	const secondLabel = "2-deadbeefcafe"
	for i := 0; i < 12 && !view.Focused(secondLabel); i++ {
		view.Key(0, ui.KeyTab)
	}
	if !view.Focused(secondLabel) {
		t.Fatal("the shortened list label was outside the keyboard path")
	}
	view.Key(0, ui.KeyEnter)
	if a.sessionDetail.threadID != second {
		t.Fatal("the shortened list label opened the wrong child")
	}
	view.Key(0, ui.KeyEscape)
	if !view.Focused(secondLabel) {
		t.Fatal("returning from the child lost focus on the shortened list label")
	}
	a.openSessionDetail(sessionIdentity{threadID: "thread-main"})
	view.Frame()
	if err := view.Click(fmt.Sprintf(a.text("sessionSubagents"), 2)); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"1-deadbeefcafe", "2-deadbeefcafe"} {
		if !slices.Contains(view.Texts(), suffix) {
			t.Fatalf("missing distinct visible suffix %q: %v", suffix, view.Texts())
		}
	}
	child := fmt.Sprintf(a.text("sessionChild"), second)
	for i := 0; i < 12 && !view.Focused(child); i++ {
		view.Key(0, ui.KeyTab)
	}
	if !view.Focused(child) {
		t.Fatal("the second child was outside the keyboard path")
	}
	view.KeyDown(ui.KeyEnter)
	view.KeyRepeat(0, ui.KeyEnter)
	view.KeyUp(ui.KeyEnter)
	if a.sessionDetail.threadID != second {
		t.Fatal("holding Enter on the child did not keep the exact child open")
	}
	parent := a.text("sessionParent")
	parentAction, ok := view.AccessByRole(ui.RoleButton, parent)
	if !ok || parentAction.Description != "スレッド ID: thread-main" {
		t.Fatalf("parent action lost its exact destination without a working directory: %+v", parentAction)
	}
	for i := 0; i < 12 && !view.Focused(parent); i++ {
		view.Key(0, ui.KeyTab)
	}
	if !view.Focused(parent) {
		t.Fatal("the parent action was outside the keyboard path")
	}
	view.KeyDown(ui.KeySpace)
	view.KeyRepeat(0, ui.KeySpace)
	view.KeyUp(ui.KeySpace)
	if a.sessionDetail.threadID != "thread-main" || !view.Focused(child) {
		t.Fatal("holding Space on the parent action did not keep the parent open and restore the child action")
	}
}

func TestManagedSessionRelationshipsRejectInvalidGraph(t *testing.T) {
	for _, tc := range []struct {
		name string
		rows []sessionRow
	}{
		{"missing parent", []sessionRow{{ThreadID: "child", ParentThreadID: "missing"}}},
		{"cycle and feeder", []sessionRow{{ThreadID: "root", ParentThreadID: "side"}, {ThreadID: "side", ParentThreadID: "root"}, {ThreadID: "child", ParentThreadID: "root"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := sessionReport{Sessions: tc.rows}
			report.normalizeManagedSessionLinks()
			for _, row := range tc.rows {
				if parent, children := report.managedSessionLinks(row.ThreadID); parent != "" || len(children) != 0 {
					t.Fatalf("off-report or cyclic relationships were navigable: %q, %+v", parent, children)
				}
			}
		})
	}
}

func TestProjectRefreshLeavesCurrentSessionObservationFresh(t *testing.T) {
	a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{Stdout: []byte(sessionsJSON)}, nil
	})
	t.Cleanup(a.Close)
	updates := make(chan func(), 2)
	a.Publish = func(fn func()) { updates <- fn }
	observedAt, err := time.Parse(time.RFC3339Nano, sessionsObservedAt)
	if err != nil {
		t.Fatal(err)
	}
	a.Now = func() time.Time { return observedAt.Add(time.Second) }
	a.setManagementSection(managementSessions)
	a.readSessions()
	receiveUpdate(t, updates)()
	if a.freshSessionWaitCount(a.Now()) == 0 {
		t.Fatal("session fixture has no fresh wait")
	}
	a.setManagementSection(managementProject)
	view := ui.NewTester(a.ManagementView, 820, 650)
	if a.managementLoading {
		receiveUpdate(t, updates)()
		view.Frame()
	}
	view.Key(ui.Cmd, ui.KeyR)
	if a.freshSessionWaitCount(a.Now()) == 0 {
		t.Fatal("Project metadata refresh invalidated the unchanged Sessions observation")
	}
}
