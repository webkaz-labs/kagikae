package overview

import (
	"context"
	"errors"
	"fmt"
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

// Matches the frozen CLI envelope in internal/cmd/sessions_herdr_test.go.
const herdrSessionsJSON = `{"actual_auth":"unknown","observed_at":"2026-06-11T01:23:45Z","schema_version":1,"scope":"current_caller_pane","sessions":[{"cwd":"/code/side-project","herdr_status":"working","session_ref":{"agent":"codex","kind":"id","source":"herdr:codex","value":"main"}}],"source":"herdr","state":"available","tool":"codex","truncated":false}`

func TestHerdrSessionReaderBoundary(t *testing.T) {
	rowStart := strings.Index(herdrSessionsJSON, `[{"cwd"`)
	rowEnd := strings.Index(herdrSessionsJSON, `],"source"`) + 1
	empty := herdrSessionsJSON[:rowStart] + `[]` + herdrSessionsJSON[rowEnd:]
	for _, test := range []struct {
		name, raw, state string
		warning, failure bool
	}{
		{"available", herdrSessionsJSON, "available", false, false},
		{"warning", herdrSessionsJSON, "partial", true, false},
		{"partial", strings.Replace(herdrSessionsJSON, `"available"`, `"partial"`, 1), "partial", false, false},
		{"idle", strings.Replace(herdrSessionsJSON, `"working"`, `"idle"`, 1), "available", false, false},
		{"blocked", strings.Replace(herdrSessionsJSON, `"working"`, `"blocked"`, 1), "available", false, false},
		{"done", strings.Replace(herdrSessionsJSON, `"working"`, `"done"`, 1), "available", false, false},
		{"unknown", strings.Replace(herdrSessionsJSON, `"working"`, `"unknown"`, 1), "available", false, false},
		{"no cwd", strings.Replace(herdrSessionsJSON, `"cwd":"/code/side-project",`, ``, 1), "available", false, false},
		{"unavailable", strings.Replace(empty, `"available"`, `"unavailable"`, 1), "unavailable", false, false},
		{"unsupported", strings.Replace(empty, `"available"`, `"unsupported"`, 1), "unsupported", false, false},
		{"unavailable with row", strings.Replace(herdrSessionsJSON, `"available"`, `"unavailable"`, 1), "", false, false},
		{"unsupported with row", strings.Replace(herdrSessionsJSON, `"available"`, `"unsupported"`, 1), "", false, false},
		{"empty available", empty, "", false, false},
		{"empty partial", strings.Replace(empty, `"available"`, `"partial"`, 1), "", false, false},
		{"extra row", herdrSessionsJSON[:rowEnd-1] + "," + herdrSessionsJSON[rowStart+1:rowEnd-1] + herdrSessionsJSON[rowEnd-1:], "", false, false},
		{"managed report", sessionsJSON, "", false, false},
		{"thread field", strings.Replace(herdrSessionsJSON, `"cwd":`, `"thread_id":"thread-main","cwd":`, 1), "", false, false},
		{"runtime status field", strings.Replace(herdrSessionsJSON, `"cwd":`, `"status":"active","cwd":`, 1), "", false, false},
		{"approval field", strings.Replace(herdrSessionsJSON, `"cwd":`, `"active_flags":[],"cwd":`, 1), "", false, false},
		{"ref field", strings.Replace(herdrSessionsJSON, `"agent":"codex"`, `"agent":"codex","title":"CANARY"`, 1), "", false, false},
		{"unknown field", strings.Replace(herdrSessionsJSON, `"tool":"codex"`, `"tool":"codex","title":"CANARY"`, 1), "", false, false},
		{"schema", strings.Replace(herdrSessionsJSON, `"schema_version":1`, `"schema_version":2`, 1), "", false, false},
		{"source", strings.Replace(herdrSessionsJSON, `"source":"herdr"`, `"source":"managed_server"`, 1), "", false, false},
		{"scope", strings.Replace(herdrSessionsJSON, `"current_caller_pane"`, `"real_home_managed"`, 1), "", false, false},
		{"tool", strings.Replace(herdrSessionsJSON, `"tool":"codex"`, `"tool":"claude"`, 1), "", false, false},
		{"auth", strings.Replace(herdrSessionsJSON, `"actual_auth":"unknown"`, `"actual_auth":"main"`, 1), "", false, false},
		{"missing truncation", strings.Replace(herdrSessionsJSON, `,"truncated":false`, ``, 1), "", false, false},
		{"true truncation", strings.Replace(herdrSessionsJSON, `"truncated":false`, `"truncated":true`, 1), "", false, false},
		{"zero time", strings.Replace(herdrSessionsJSON, `2026-06-11T01:23:45Z`, `0001-01-01T00:00:00Z`, 1), "", false, false},
		{"null rows", herdrSessionsJSON[:rowStart] + `null` + herdrSessionsJSON[rowEnd:], "", false, false},
		{"missing ref value", strings.Replace(herdrSessionsJSON, `,"value":"main"`, ``, 1), "", false, false},
		{"mismatched ref", strings.Replace(herdrSessionsJSON, `"value":"main"`, `"value":"side"`, 1), "", false, false},
		{"ref source", strings.Replace(herdrSessionsJSON, `herdr:codex`, `herdr:claude`, 1), "", false, false},
		{"ref agent", strings.Replace(herdrSessionsJSON, `"agent":"codex"`, `"agent":"claude"`, 1), "", false, false},
		{"path ref", strings.Replace(herdrSessionsJSON, `"kind":"id"`, `"kind":"path"`, 1), "", false, false},
		{"future status", strings.Replace(herdrSessionsJSON, `"working"`, `"future"`, 1), "", false, false},
		{"missing status", strings.Replace(herdrSessionsJSON, `"herdr_status":"working",`, ``, 1), "", false, false},
		{"unsafe cwd", strings.Replace(herdrSessionsJSON, `/code/side-project`, `/code/../CANARY`, 1), "", false, false},
		{"invalid utf8", strings.Replace(herdrSessionsJSON, `/code/side-project`, "/code/\xff", 1), "", false, false},
		{"trailing", herdrSessionsJSON + ` {}`, "", false, false},
		{"oversized", strings.Repeat("x", (1<<20)+1), "", false, false},
		{"exit", herdrSessionsJSON, "", false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			binary := filepath.Join(t.TempDir(), "kae")
			calls := 0
			r, _ := NewReader(binary, func(ctx context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				calls++
				deadline, ok := ctx.Deadline()
				if !ok || time.Until(deadline) > 5*time.Second || !reflect.DeepEqual(req, runner.ReadRequest{Binary: binary, Dir: filepath.Dir(binary), Args: []string{"sessions", "codex", "--source", "herdr", "--json"}}) {
					t.Error("unbounded or nonfixed Herdr request", req)
				}
				if test.failure {
					return runner.ReadResult{ExitCode: 1}, errors.New("CANARY")
				}
				return runner.ReadResult{Stdout: []byte(test.raw), Warning: test.warning}, nil
			})
			got, err := r.herdrSessions(t.Context(), "main")
			if calls != 1 || got.State != test.state || (err != nil) != (test.state == "") || err != nil && strings.Contains(err.Error(), "CANARY") {
				t.Fatalf("state=%q error=%v calls=%d", got.State, err, calls)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if _, err := r.herdrSessions(ctx, "main"); err == nil || calls != 1 {
				t.Fatal("canceled request invoked runner")
			}
		})
	}
}

func TestHerdrAndManagedDecodersStaySeparate(t *testing.T) {
	r, _ := NewReader(filepath.Join(t.TempDir(), "kae"), func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{Stdout: []byte(herdrSessionsJSON)}, nil
	})
	if _, err := r.sessions(t.Context()); err == nil {
		t.Fatal("Herdr report accepted as managed server")
	}
	for _, id := range []string{"", "main/side", strings.Repeat("x", 129)} {
		r.run = func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
			t.Fatal("unsafe expected session ID invoked CLI")
			return runner.ReadResult{}, errRead
		}
		if _, err := r.herdrSessions(t.Context(), id); err == nil {
			t.Fatal("unsafe expected ID accepted")
		}
	}
}

func TestSessionSourceSelectionClearsRowsWithoutIO(t *testing.T) {
	calls := 0
	a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		calls++
		return runner.ReadResult{Stdout: []byte(herdrSessionsJSON)}, nil
	})
	if a.sessionSource != sessionSourceManaged {
		t.Fatal("managed server is not the launch default")
	}
	a.sessions = &sessionReport{ObservedAt: testNow, Truncated: new(bool)}
	a.setManagementSection(managementSessions)
	tt := ui.NewTester(a.ManagementView, 360, 1800)
	if err := tt.Click(a.text("sessionsSource:herdr")); err != nil {
		t.Fatal(err)
	}
	if calls != 0 || a.sessions != nil || a.sessionStale || a.sessionState != "" {
		t.Fatal("source choice read or retained another source's rows")
	}
	for _, blocked := range []string{"apply", "drain", "closed"} {
		a.switchApplying, a.collectionBusy, a.closed = blocked == "apply", blocked == "drain", blocked == "closed"
		a.setSessionSource(sessionSourceManaged)
		if a.sessionSource != sessionSourceHerdr || calls != 0 {
			t.Fatal("blocked source change succeeded", blocked)
		}
	}
	a.switchApplying, a.collectionBusy, a.closed = false, false, false
	a.herdrSessions = &herdrSessionReport{ObservedAt: testNow}
	tt.Frame()
	if err := tt.Click(a.text("sessionsSource:managed_server")); err != nil {
		t.Fatal(err)
	}
	if a.herdrSessions != nil || a.sessionSource != sessionSourceManaged || calls != 0 {
		t.Fatal("managed choice retained Herdr rows or performed IO")
	}
}

func TestManagedFailureOffersExplicitHerdrCallerRead(t *testing.T) {
	var calls [][]string
	a := sessionApp(t, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		calls = append(calls, req.Args)
		if slices.Contains(req.Args, "--source") {
			return runner.ReadResult{Stdout: []byte(herdrSessionsJSON)}, nil
		}
		return runner.ReadResult{}, errRead
	})
	a.herdrCallerPresent, a.herdrExpectedSessionID = true, "main"
	updates := make(chan func(), 2)
	a.Publish = func(fn func()) { updates <- fn }
	a.setManagementSection(managementSessions)
	view := ui.NewTester(a.ManagementView, 360, 840)
	callerRead := a.text("sessionsReadCaller")
	if view.HasText(callerRead) {
		t.Fatal("caller action appeared before a managed connection failure")
	}
	if err := view.Click(a.text("sessionsRead")); err != nil {
		t.Fatal(err)
	}
	receiveUpdate(t, updates)()
	view.Frame()
	if len(calls) != 1 || a.sessionSource != sessionSourceManaged || !view.HasText(a.text("sessionFailed:managed_server")) {
		t.Fatal("managed failure started a fallback or lost its status")
	}
	a.herdrCallerPresent = false
	view.Frame()
	if view.HasText(callerRead) {
		t.Fatal("caller action appeared without the verified launch context")
	}
	a.herdrCallerPresent = true
	generation := a.sessionGeneration
	a.HideManagement()
	a.readHerdrAfterManagedFailure(generation)
	if a.sessionSource != sessionSourceManaged || a.sessionLoading {
		t.Fatal("a queued caller action survived closing management")
	}
	view.Frame()
	for i := 0; i < 20 && !view.Focused(callerRead); i++ {
		view.Key(0, ui.KeyTab)
	}
	if !view.Focused(callerRead) {
		t.Fatal("caller action is not reachable after the failure")
	}
	view.Key(0, ui.KeyEnter)
	receiveUpdate(t, updates)()
	view.Frame()
	want := [][]string{{"sessions", "codex", "--json"}, {"sessions", "codex", "--source", "herdr", "--json"}}
	if !reflect.DeepEqual(calls, want) || a.sessionSource != sessionSourceHerdr || a.herdrSessions == nil || len(a.herdrSessions.Sessions) != 1 ||
		a.sessions != nil || !view.Focused(a.text("sessionsSource:herdr")) || view.HasText(callerRead) {
		t.Fatalf("explicit read did not switch sources, publish one caller row and preserve focus: %v", calls)
	}
}

func TestHerdrMissingLaunchContextNeverQueries(t *testing.T) {
	for _, test := range []struct {
		id      string
		present bool
	}{{"", false}, {"main", false}, {"", true}} {
		a := NewWithHerdrCaller(false, test.id, test.present)
		a.live, a.ManagementAccount, a.ManagementTool = true, "codex/main", "codex"
		a.Reader, _ = NewReader(filepath.Join(t.TempDir(), "kae"), func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
			t.Fatal("missing launch context invoked CLI or fallback")
			return runner.ReadResult{}, errRead
		})
		a.Publish = func(func()) { t.Fatal("missing context scheduled a worker") }
		a.setSessionSource(sessionSourceHerdr)
		a.readSessions()
		if a.sessionState != "unavailable" || a.sessionLoading || a.herdrSessions != nil {
			t.Fatal("missing context presented a fresh or empty success")
		}
		a.setManagementSection(managementSessions)
		tt := ui.NewTester(a.ManagementView, 360, 1800)
		button, ok := tt.AccessByRole(ui.RoleButton, a.text("sessionsRead"))
		notice := a.text("herdrCallerMissingShort")
		if !ok || !button.Disabled || !strings.Contains(button.Description, notice) || !tt.HasText(notice) ||
			tt.HasText(a.text("sessionsEmpty")) || tt.HasText(a.text("notRead")) || tt.HasText(a.text("sessionFailed:herdr")) {
			t.Fatal("missing context notice was not distinct")
		}
		if err := tt.Click(a.text("sessionsSourceDetails")); err != nil {
			t.Fatal(err)
		}
		if !tt.HasText(a.text("herdrCallerMissing")) {
			t.Fatal("full missing-context remedy was unavailable")
		}
	}
}

func TestHerdrSourceLifetimeAndRetention(t *testing.T) {
	updates := make(chan func(), 4)
	fail := false
	calls := 0
	a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		calls++
		if fail {
			return runner.ReadResult{}, errRead
		}
		return runner.ReadResult{Stdout: []byte(herdrSessionsJSON)}, nil
	})
	a.herdrCallerPresent, a.herdrExpectedSessionID = true, "main"
	a.Publish = func(fn func()) { updates <- fn }
	a.setSessionSource(sessionSourceHerdr)
	a.setManagementSection(managementSessions)
	a.readSessions()
	receiveUpdate(t, updates)()
	original := a.herdrSessions
	if original == nil || a.sessions != nil || a.sessionStale || calls != 1 {
		t.Fatal("Herdr read used managed storage or failed")
	}
	fail = true
	a.readSessions()
	receiveUpdate(t, updates)()
	if a.herdrSessions != original || !a.sessionStale || a.sessionState != "unavailable" {
		t.Fatal("same-source failure lost original observation/time")
	}
	view := ui.NewTester(a.ManagementView, 360, 900)
	if !view.HasText(a.text("sessionFailed:herdr")) || view.HasText(a.text("sessionFailed:managed_server")) {
		t.Fatal("failed Herdr read did not identify its source")
	}
	fail = false
	a.readSessions()
	late := receiveUpdate(t, updates)
	a.setSessionSource(sessionSourceManaged)
	a.setSessionSource(sessionSourceHerdr)
	late()
	if a.herdrSessions != nil || a.sessions != nil || a.sessionLoading || a.sessionState != "" || calls != 3 {
		t.Fatal("source round trip accepted a superseded callback or fetched automatically")
	}
}

func TestHerdrSessionViews(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		wantStatus := "Herdr-reported status: blocked"
		if japanese {
			wantStatus = "Herdr が示す状態: 進行停止"
		}
		for _, dark := range []bool{false, true} {
			for _, width := range []int{360, 450} {
				a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
					t.Fatal("rendering issued a request")
					return runner.ReadResult{}, errRead
				})
				a.Japanese = japanese
				a.herdrCallerPresent = true
				a.setSessionSource(sessionSourceHerdr)
				cwd := "/code/side-project/a-long-directory-name/a-second-long-directory-name-with-a-long-project-suffix"
				a.herdrSessions = &herdrSessionReport{ObservedAt: testNow, State: "available", Sessions: []herdrSessionRow{{SessionRef: herdrSessionReference{Source: "herdr:codex", Agent: "codex", Kind: "id", Value: strings.Repeat("session-", 16)}, HerdrStatus: "blocked", CWD: &cwd}}}
				a.sessionState = "available"
				a.setManagementSection(managementSessions)
				view := func(c *ui.Context) {
					ui.Column(c).Fill().Children(func() {
						ui.Text(c, "Synthetic / 架空データ").Padding(8)
						ui.Box(c).Grow(1).FillWidth().Children(func() { a.ManagementView(c) })
					})
				}
				tt := ui.NewTesterWith(view, width, 2400, ui.TesterOptions{Dark: dark})
				for _, text := range []string{a.text("sessionsSource:herdr"), a.text("herdrSessionsScopeShort"), wantStatus, a.text("observed") + " " + testNow.Local().Format("01/02 15:04")} {
					if !tt.HasText(text) {
						t.Fatal("missing source-specific Herdr label", text)
					}
				}
				for _, key := range []string{"sessionsSource:managed_server", "sessionsSource:herdr", "sessionsRead"} {
					button, ok := tt.Access(a.text(key))
					if !ok || button.Bounds.X < 0 || button.Bounds.X+button.Bounds.W > float32(width)+1 {
						t.Fatal("Herdr action overflowed", key, button.Bounds)
					}
				}
				writeTestPNG(t, os.Getenv("KAE_SESSIONS_RENDER_DIR"), fmt.Sprintf("herdr-ja%v-dark%v-%d", japanese, dark, width), tt.Image())
				for _, key := range []string{"herdrSessionsScope", "herdrSessionsConnection", "sessionsContextNote"} {
					if tt.HasText(a.text(key)) {
						t.Fatal("collapsed source details still shown", key)
					}
				}
				if err := tt.Click(a.text("sessionsSourceDetails")); err != nil {
					t.Fatal(err)
				}
				for _, key := range []string{"herdrSessionsScope", "herdrSessionsConnection", "sessionsContextNote"} {
					if !tt.HasText(a.text(key)) {
						t.Fatal("expanded source details missing", key)
					}
				}
				for _, key := range []string{"sessionsScope", "sessionsConnection", "sessionsConnectionWarning", "sessionFlag:waiting_on_approval", "sessionFlag:waiting_on_user_input"} {
					if slices.Contains(tt.Texts(), a.text(key)) {
						t.Fatal("Herdr metadata became managed server activity or approval", key)
					}
				}
				if err := tt.Click("a-second-long-directory-name-with-a-long-project-suffix / ion-session-"); err != nil {
					t.Fatal(err)
				}
				heading, ok := tt.AccessByRole(ui.RoleHeading, "a-second-long-directory-name-with-a-long-project-suffix")
				if !ok || heading.Bounds.X+heading.Bounds.W > float32(width)+1 || (width == 360 && heading.Bounds.H < 35) {
					t.Fatalf("project heading did not wrap at %d: %+v", width, heading)
				}
				label := a.text("sessionIdentifiers")
				disclosure, ok := tt.AccessByRole(ui.RoleDisclosure, label)
				if !ok || !disclosure.Focusable || disclosure.Expanded || tt.HasText(a.text("sessionCWD")+": "+cwd) {
					t.Fatal("session identifiers should be collapsed and keyboard reachable", disclosure)
				}
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				for _, text := range []string{a.text("herdrSessionRef") + ": herdr:codex / codex / id / " + a.herdrSessions.Sessions[0].SessionRef.Value, a.text("sessionCWD") + ": " + cwd} {
					bounds, ok := tt.Find(text)
					if !ok || bounds.X < 0 || bounds.X+bounds.W > float32(width)+1 || bounds.H < 20 {
						t.Fatalf("Herdr evidence did not wrap at %d: %+v", width, bounds)
					}
				}
				if tt.HasText(a.text("sessionFlag:waiting_on_approval")) || !tt.HasText(a.text("sessionActivityUnavailable")) {
					t.Fatal("Herdr detail supplied activity evidence without a binding")
				}
			}
		}
	}
}

func TestHerdrSourceChangeCancelsAndDrainsRead(t *testing.T) {
	started, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	updates := make(chan func(), 1)
	calls := 0
	a := sessionApp(t, func(ctx context.Context, _ runner.ReadRequest) (runner.ReadResult, error) {
		calls++
		close(started)
		<-ctx.Done()
		close(canceled)
		<-release
		return runner.ReadResult{}, ctx.Err()
	})
	a.herdrCallerPresent, a.herdrExpectedSessionID = true, "main"
	a.Publish = func(fn func()) { updates <- fn }
	a.setSessionSource(sessionSourceHerdr)
	a.readSessions()
	waitSignal(t, started, "Herdr read did not start")
	a.setSessionSource(sessionSourceManaged)
	waitSignal(t, canceled, "source choice did not cancel Herdr read")
	a.readSessions()
	if !a.sessionRequestBusy() || a.sessionLoading || calls != 1 {
		t.Fatal("source choice allowed overlapping read IO")
	}
	close(release)
	receiveUpdate(t, updates)()
	if a.sessionRequestBusy() || a.herdrSessions != nil || a.sessions != nil || a.sessionState != "" {
		t.Fatal("canceled Herdr read changed the next source or did not drain")
	}
}

func TestHerdrInjectedLaunchIDRejectsReplacement(t *testing.T) {
	for _, expectedID := range []string{"main", "side"} {
		a := NewWithHerdrCaller(false, expectedID, true)
		a.live, a.ManagementAccount, a.ManagementTool = true, "codex/main", "codex"
		a.Reader, _ = NewReader(filepath.Join(t.TempDir(), "kae"), func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
			return runner.ReadResult{Stdout: []byte(herdrSessionsJSON)}, nil
		})
		updates := make(chan func(), 1)
		a.Publish = func(fn func()) { updates <- fn }
		a.setSessionSource(sessionSourceHerdr)
		a.SetManagementAccount("codex/side")
		a.setProject(t.TempDir())
		a.readSessions()
		receiveUpdate(t, updates)()
		wantState := "unavailable"
		if expectedID == "main" {
			wantState = "available"
		}
		if (a.herdrSessions != nil) != (expectedID == "main") || a.sessionState != wantState {
			t.Fatal("account/project selection replaced the captured expected session", expectedID, a.sessionState)
		}
	}
}
