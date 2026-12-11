package overview

import (
	"context"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func claudeLiveJSON(registry, rows string) string {
	return `{"schema_version":1,"tool":"claude","source":"statusline","scope":"real_home_shared","state":"available",` +
		`"observed_at":"2026-12-10T01:05:00Z","actual_auth":"unknown","truncated":false,"registry":` + registry + `,"sessions":[` + rows + `]}`
}

// The connected Claude tab lists the registry's running sessions only on its
// read action, without a statusline, and drops them on dismissal.
func TestClaudeLiveSessionList(t *testing.T) {
	const rows = `{"session_id":"claude-busy","registry":{"status":"busy","started_at":"2026-12-10T00:00:00Z","cwd":"/code/side-project"}},` +
		`{"session_id":"claude-idle","seen_at":"2026-12-10T01:00:00Z","registry":{"status":"idle","started_at":"2026-12-09T00:00:00Z"}},` +
		`{"session_id":"claude-closed","seen_at":"2026-12-10T01:00:00Z"}`
	for _, tc := range []struct {
		name, raw  string
		want, omit []string
	}{
		{
			name: "running", raw: claudeLiveJSON(`{"state":"available","truncated":false}`, rows),
			want: []string{"side-project", "Busy", "Idle", "Session list received"}, omit: []string{"claude-closed"},
		},
		{name: "truncated", raw: claudeLiveJSON(`{"state":"available","truncated":true}`, rows), want: []string{"The display limit was reached."}},
		{
			name: "unavailable registry", raw: claudeLiveJSON(`{"state":"unavailable","truncated":false}`, `{"session_id":"claude-closed","seen_at":"2026-12-10T01:00:00Z"}`),
			want: []string{"Live session readings are unavailable."}, omit: []string{"The source returned an empty list."},
		},
		{
			name: "unsupported registry", raw: claudeLiveJSON(`{"state":"unsupported","truncated":false}`, ""),
			want: []string{"Live session readings are unavailable."}, omit: []string{"The source returned an empty list."},
		},
		{name: "empty registry", raw: claudeLiveJSON(`{"state":"available","truncated":false}`, ""), want: []string{"The source returned an empty list."}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			a := sessionApp(t, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				calls++
				if strings.Join(req.Args, " ") != "sessions claude --json" {
					t.Errorf("request %v", req.Args)
				}
				return runner.ReadResult{Stdout: []byte(tc.raw)}, nil
			})
			updates := make(chan func(), 2)
			a.Publish = func(fn func()) { updates <- fn }
			a.setManagementTool("claude")
			a.setManagementSection(managementTool)
			tt := ui.NewTester(a.ManagementView, 450, 900)
			if calls != 0 || !tt.HasText(a.text("claudeSessionsReadHint")) {
				t.Fatal("opening the tab read sessions or hid the read hint", tt.Texts())
			}
			if err := tt.Click(a.text("claudeSessionsRead")); err != nil {
				t.Fatal(err)
			}
			receiveUpdate(t, updates)()
			tt.Frame()
			for _, want := range tc.want {
				if !tt.HasText(want) {
					t.Errorf("missing %q: %v", want, tt.Texts())
				}
			}
			for _, omit := range tc.omit {
				if strings.Contains(strings.Join(tt.Texts(), "\n"), omit) {
					t.Errorf("unexpected %q: %v", omit, tt.Texts())
				}
			}
			if tc.name == "running" && len(claudeLiveObservation(*a.claudeLive.report).Rows) != 2 {
				t.Fatal("the list holds a session the registry does not list as running")
			}
			a.DismissClaudeSessionSnapshot()
			tt.Frame()
			if a.claudeLive.report != nil || tt.HasText("side-project") {
				t.Fatal("dismissal kept the live list")
			}
		})
	}
}

// A failed read says so and keeps no rows.
func TestClaudeLiveSessionListFailure(t *testing.T) {
	a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{}, errRead
	})
	updates := make(chan func(), 2)
	a.Publish = func(fn func()) { updates <- fn }
	a.setManagementTool("claude")
	a.setManagementSection(managementTool)
	a.readClaudeLive()
	receiveUpdate(t, updates)()
	tt := ui.NewTester(a.ManagementView, 450, 900)
	if !tt.HasText(a.text("claudeSessionsReadFailed")) || a.claudeLive.report != nil {
		t.Fatal("failure not stated", tt.Texts())
	}
}
