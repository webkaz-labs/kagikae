package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/sessionadoption"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
)

func claudeStatuslineInput(id string, five, week int64) []byte {
	return fmt.Appendf(nil, `{"session_id":%q,"rate_limits":{"five_hour":{"used_percentage":37,"resets_at":%d},"seven_day":{"used_percentage":81,"resets_at":%d}}}`, id, five, week)
}

// writeTargetWindows writes the target account's own statusline record as the
// bridge does for a callback attributed to it.
func writeTargetWindows(t *testing.T, app *App, name string, five, week int64) {
	t.Helper()
	dir := app.Paths.AccountDir(constants.ToolClaude, name)
	acc, found, err := account.Load(dir)
	if err != nil || !found || acc.ClaudeIdentityDigest == "" {
		t.Fatalf("account %s has no identity digest: %v", name, err)
	}
	if _, err := claudeadapter.ParseStatuslineInput(claudeStatuslineInput("unused", five, week)).CaptureUsage(app.Now(), func() claudeadapter.StatuslineDestination {
		return claudeadapter.StatuslineDestination{Dir: dir, Owner: acc.ClaudeIdentityDigest, Generation: acc.CapturedAt}
	}); err != nil {
		t.Fatal(err)
	}
}

type claudeSessionsJSON struct {
	SchemaVersion int    `json:"schema_version"`
	Tool          string `json:"tool"`
	Source        string `json:"source"`
	Scope         string `json:"scope"`
	State         string `json:"state"`
	ActualAuth    string `json:"actual_auth"`
	Adoption      *struct {
		Account string `json:"account"`
		State   string `json:"state"`
	} `json:"adoption"`
	Sessions []struct {
		SessionID string    `json:"session_id"`
		SeenAt    time.Time `json:"seen_at"`
		Adoption  *struct {
			State      string     `json:"state"`
			Reason     string     `json:"reason"`
			EvidenceAt *time.Time `json:"evidence_at"`
		} `json:"adoption"`
	} `json:"sessions"`
}

func TestSessionsClaudeOfflineEnvelope(t *testing.T) {
	app := testApp(t, nil)
	app.dialUnix = func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("kae sessions claude connected")
		return nil, nil
	}
	app.Env.LookPath = func(string) (string, error) { t.Fatal("kae sessions claude looked up a tool"); return "", nil }
	code, out := captureStdout(t, func() int { return runClaudeSessions(app, true) })
	const want = `{
  "schema_version": 1,
  "tool": "claude",
  "source": "statusline",
  "scope": "real_home_shared",
  "state": "available",
  "observed_at": "2026-06-11T01:23:45Z",
  "actual_auth": "unknown",
  "truncated": false,
  "sessions": []
}
`
	if code != 0 || out != want {
		t.Fatalf("envelope:\n%s", out)
	}
	if err := os.WriteFile(filepath.Join(app.Paths.StateDir, claudeadapter.SessionRecordsFile), []byte("{"), 0o600); err != nil {
		if err := os.MkdirAll(app.Paths.StateDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(app.Paths.StateDir, claudeadapter.SessionRecordsFile), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_, out = captureStdout(t, func() int { return runClaudeSessions(app, true) })
	var report claudeSessionsJSON
	if json.Unmarshal([]byte(out), &report) != nil || report.State != constants.SessionUnavailable || len(report.Sessions) != 0 {
		t.Fatalf("invalid file: %s", out)
	}
}

func TestSessionsClaudeAdoptionRows(t *testing.T) {
	for _, tc := range []struct {
		name          string
		targetWindows bool
		equalWindows  bool
		adopt         string
		report        string
		reason        string
	}{
		{name: "adopted and pending", targetWindows: true, adopt: constants.AdoptionAdopted, report: constants.AdoptionPending},
		{name: "no target window", adopt: constants.AdoptionUnknown, reason: constants.AdoptionReasonNoWindow, report: constants.AdoptionUnknown},
		{name: "indistinguishable", targetWindows: true, equalWindows: true, adopt: constants.AdoptionUnknown, reason: constants.AdoptionReasonIndistinguishable, report: constants.AdoptionUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResidentFixture(t)
			app := f.app
			now := app.Now().UTC()
			switchedAt := now.Add(-time.Hour)
			out := claudeadapter.SessionValue{FiveHourResetsAt: now.Unix() + 2*3600, SevenDayResetsAt: now.Unix() + 4*86400}
			tgt := claudeadapter.SessionValue{FiveHourResetsAt: now.Unix() + 3*3600, SevenDayResetsAt: now.Unix() + 5*86400}
			if tc.equalWindows {
				tgt = out
			}
			record := func(id string, v claudeadapter.SessionValue, at time.Duration) {
				if err := claudeadapter.RecordStatuslineSession(app.Paths.StateDir, id, v, now.Add(at)); err != nil {
					t.Fatal(err)
				}
			}
			record("s-adopt", out, -2*time.Hour)
			record("s-wait", out, -2*time.Hour)
			record("s-wait", out, -10*time.Minute) // a repeat after the switch
			record("s-new", tgt, -5*time.Minute)   // not covered by the receipt
			record("s-adopt", tgt, -30*time.Minute)
			if tc.targetWindows {
				writeTargetWindows(t, app, "main", tgt.FiveHourResetsAt, tgt.SevenDayResetsAt)
			}
			receipt := &state.ClaudeAdoptionReceipt{SwitchedAt: switchedAt, Account: "main", Sessions: []state.ClaudeAdoptionSession{
				{SessionID: "s-adopt", FiveHourResetsAt: out.FiveHourResetsAt, SevenDayResetsAt: out.SevenDayResetsAt},
				{SessionID: "s-wait", FiveHourResetsAt: out.FiveHourResetsAt, SevenDayResetsAt: out.SevenDayResetsAt},
			}}
			if _, err := app.mutateState(func(st *state.State) {
				st.Active[constants.ToolClaude] = "main"
				st.SessionAdoption = &state.SessionAdoption{Claude: receipt}
			}); err != nil {
				t.Fatal(err)
			}
			backend := &accountOperationBackend{Backend: mustBackend(t, app)}
			app.backendForTest = backend
			code, raw := captureStdout(t, func() int { return runClaudeSessions(app, true) })
			mustExit(t, constants.ExitOK, code, raw)
			var report claudeSessionsJSON
			if err := json.Unmarshal([]byte(raw), &report); err != nil || report.Adoption == nil || len(report.Sessions) != 3 {
				t.Fatalf("report %s", raw)
			}
			if report.Adoption.Account != "main" || report.Adoption.State != tc.report {
				t.Fatalf("report adoption %+v", report.Adoption)
			}
			order := []string{report.Sessions[0].SessionID, report.Sessions[1].SessionID, report.Sessions[2].SessionID}
			if strings.Join(order, ",") != "s-new,s-wait,s-adopt" {
				t.Fatalf("order %v", order)
			}
			rows := map[string]*struct {
				State      string     `json:"state"`
				Reason     string     `json:"reason"`
				EvidenceAt *time.Time `json:"evidence_at"`
			}{}
			for _, row := range report.Sessions {
				rows[row.SessionID] = row.Adoption
			}
			if rows["s-new"] != nil {
				t.Fatal("a session the receipt does not cover has adoption")
			}
			adopt := rows["s-adopt"]
			if adopt == nil || adopt.State != tc.adopt || adopt.Reason != tc.reason {
				t.Fatalf("s-adopt %+v", adopt)
			}
			if tc.adopt == constants.AdoptionAdopted && (adopt.EvidenceAt == nil || !adopt.EvidenceAt.Equal(now.Add(-30*time.Minute))) {
				t.Fatalf("evidence_at %v", adopt.EvidenceAt)
			}
			if wait := rows["s-wait"]; wait == nil || (tc.targetWindows && !tc.equalWindows && wait.State != constants.AdoptionPending) {
				t.Fatalf("s-wait %+v", wait)
			}
			if len(backend.ops) != 0 {
				t.Fatalf("read the secret store: %v", backend.ops)
			}
			_, human := captureStdout(t, func() int { return runClaudeSessions(app, false) })
			for _, text := range []string{raw, human} {
				for _, banned := range []string{fmt.Sprint(out.FiveHourResetsAt), fmt.Sprint(tgt.SevenDayResetsAt), "37", "81", "you@example.com", "side"} {
					if strings.Contains(text, banned) {
						t.Errorf("output carries %q:\n%s", banned, text)
					}
				}
			}
		})
	}
}

// A receipt whose account is no longer active describes a switch that no
// longer holds: after a rollback the reading shows no adoption.
func TestSessionsClaudeIgnoresAReceiptAfterRollback(t *testing.T) {
	f := newResidentFixture(t)
	app := f.app
	now := app.Now()
	if err := claudeadapter.RecordStatuslineSession(app.Paths.StateDir, "s-1",
		claudeadapter.SessionValue{FiveHourResetsAt: now.Unix() + 3600, SevenDayResetsAt: now.Unix() + 86400}, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	f.use(t, context.Background(), commonOpts{Format: formatJSON}, constants.ToolClaude, "main")
	adoptionOf := func() *struct {
		Account string `json:"account"`
		State   string `json:"state"`
	} {
		t.Helper()
		code, raw := captureStdout(t, func() int { return runClaudeSessions(app, true) })
		mustExit(t, constants.ExitOK, code, raw)
		var report claudeSessionsJSON
		if err := json.Unmarshal([]byte(raw), &report); err != nil || len(report.Sessions) != 1 {
			t.Fatalf("report %s", raw)
		}
		if (report.Adoption == nil) != (report.Sessions[0].Adoption == nil) {
			t.Fatalf("report and row adoption disagree: %s", raw)
		}
		return report.Adoption
	}
	if a := adoptionOf(); a == nil || a.Account != "main" {
		t.Fatalf("no adoption after the switch: %+v", a)
	}
	code, out := captureStdout(t, func() int { return runRollback(context.Background(), app, commonOpts{Format: formatText}, "") })
	mustExit(t, constants.ExitOK, code, out)
	if st, err := app.loadState(); err != nil || st.Active[constants.ToolClaude] == "main" {
		t.Fatalf("the rollback left main active: %v", err)
	}
	if a := adoptionOf(); a != nil {
		t.Fatalf("a rolled-back switch still reports adoption: %+v", a)
	}
}

func TestSessionsClaudeHumanEnglishAndJapanese(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	report := claudeSessionsReport{
		sessionsEnvelope: sessionsEnvelope{
			Tool: constants.ToolClaude, State: constants.SessionAvailable, ObservedAt: at,
			Adoption: &adoptionSummary{Account: "main", SwitchedAt: at, State: constants.AdoptionUnknown},
		},
		Sessions: []claudeSessionRow{
			{SessionID: "s-1", SeenAt: at, Adoption: &sessionadoption.Row{State: constants.AdoptionUnknown, Reason: constants.AdoptionReasonIndistinguishable}},
			{SessionID: "s-2", SeenAt: at, Adoption: &sessionadoption.Row{State: constants.AdoptionAdopted}},
		},
	}
	for _, tc := range []struct {
		language string
		want     []string
	}{
		{"en", []string{
			"claude sessions (real-home shared statusline records)", "actual login: unknown", "s-1  last seen 2026-01-01T00:00:00Z",
			"new login: unknown (both accounts show the same reset times); check the account the conversation uses",
			"new login: used by a later request", "new login main since the switch at 2026-01-01T00:00:00Z: unknown for a conversation",
		}},
		{"ja", []string{
			"claude セッション（実ホームの共有 statusline の記録）", "実際のログイン: 不明", "s-1  最終確認 2026-01-01T00:00:00Z",
			"新しいログイン: 確認できません（両方のアカウントのリセット時刻が同じです）", "新しいログイン: 処理済み",
			"2026-01-01T00:00:00Z の切替後の新しいログイン main: 確認できない会話があります",
		}},
	} {
		t.Run(tc.language, func(t *testing.T) {
			if tc.language == "ja" {
				l10ntest.UseJapanese(t)
			}
			_, out := captureStdout(t, func() int { printClaudeSessions(report); return 0 })
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Fatalf("missing %q:\n%s", want, out)
				}
			}
		})
	}
}

// The bridge records a session only for the real-home shared store.
func TestStatuslineRecordsOnlyRealHomeSharedSessions(t *testing.T) {
	home := t.TempDir()
	runScope := func(getenv func(string) string) string { return claudeRunScope("main", getenv) }
	for _, tc := range []struct {
		name   string
		env    map[string]string
		record bool
		// bare is a callback with a session ID and no rate_limits, which
		// formats no usage: it advances seen_at of a session already known.
		bare bool
	}{
		{"direct shared", nil, true, false},
		{"direct shared without usage", nil, true, true},
		{"authentication override without usage", map[string]string{"CLAUDE_CODE_USE_BEDROCK": "1"}, false, true},
		{"real-home config dir", map[string]string{"CLAUDE_CONFIG_DIR": filepath.Join(home, ".claude")}, true, false},
		{"other config dir", map[string]string{"CLAUDE_CONFIG_DIR": filepath.Join(home, "code", "side-project", ".claude")}, false, false},
		{"relative config dir", map[string]string{"CLAUDE_CONFIG_DIR": ".claude"}, false, false},
		{"credential directory", map[string]string{"CLAUDE_SECURESTORAGE_CONFIG_DIR": filepath.Join(home, "store")}, false, false},
		{"authentication override", map[string]string{"CLAUDE_CODE_USE_BEDROCK": "1"}, false, false},
		{"temporary shared run", map[string]string{constants.EnvKaeClaudeRunAccount: "temporary"}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vars := map[string]string{}
			for k, v := range tc.env {
				vars[k] = v
			}
			getenv := func(key string) string { return vars[key] }
			if vars[constants.EnvKaeClaudeRunAccount] == "temporary" {
				vars[constants.EnvKaeClaudeRunAccount] = runScope(getenv)
			}
			env := adapter.Env{Home: home, Getenv: getenv, LookupEnv: func(k string) (string, bool) { v, ok := vars[k]; return v, ok }}
			app := testAppAtHome(home, vars)
			p := app.Paths
			// Each case starts without records.
			_ = os.Remove(filepath.Join(p.StateDir, claudeadapter.SessionRecordsFile))
			input := claudeStatuslineInput("s-1", 1_800_010_000, 1_800_300_000)
			if tc.bare {
				earlier := app.Now().Add(-2 * time.Minute)
				if err := claudeadapter.RecordStatuslineSession(p.StateDir, "s-1", claudeadapter.SessionValue{FiveHourResetsAt: 1_800_010_000, SevenDayResetsAt: 1_800_300_000}, earlier); err != nil {
					t.Fatal(err)
				}
				input = []byte(`{"session_id":"s-1"}`)
				if _, err := claudeStatusline(context.Background(), p, env, input, app.Now()); err != nil {
					t.Fatal(err)
				}
				records, ok := claudeadapter.ReadStatuslineSessions(p.StateDir)
				if !ok || len(records) != 1 || records[0].SeenAt.Equal(app.Now().UTC()) != tc.record {
					t.Fatalf("records %+v (ok %v), want seen_at advanced %v", records, ok, tc.record)
				}
				return
			}
			if _, err := claudeStatusline(context.Background(), p, env, input, app.Now()); err != nil {
				t.Fatal(err)
			}
			records, ok := claudeadapter.ReadStatuslineSessions(p.StateDir)
			if !ok || (len(records) == 1) != tc.record {
				t.Fatalf("records %+v (ok %v), want recorded %v", records, ok, tc.record)
			}
			if tc.record && records[0].SessionValue != (claudeadapter.SessionValue{FiveHourResetsAt: 1_800_010_000, SevenDayResetsAt: 1_800_300_000}) {
				t.Fatalf("value %+v", records[0])
			}
		})
	}
}

// A record that cannot be written never changes the statusline summary.
func TestStatuslineSummaryIgnoresSessionRecordFailures(t *testing.T) {
	home := t.TempDir()
	app := testAppAtHome(home, nil)
	env := adapter.Env{Home: home, Getenv: func(string) string { return "" }, LookupEnv: func(string) (string, bool) { return "", false }}
	input := claudeStatuslineInput("s-1", app.Now().Unix()+3600, app.Now().Unix()+86400)
	before, err := claudeStatusline(context.Background(), app.Paths, env, input, app.Now())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(app.Paths.StateDir, claudeadapter.SessionRecordsFile)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	after, err := claudeStatusline(context.Background(), app.Paths, env, input, app.Now())
	if _, ok := claudeadapter.ReadStatuslineSessions(app.Paths.StateDir); ok {
		t.Fatal("the record path was read")
	}
	if err != nil || after != before || before == "" {
		t.Fatalf("summary %q -> %q (%v)", before, after, err)
	}
}
