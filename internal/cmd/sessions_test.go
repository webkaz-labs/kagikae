package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/sessionadoption"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
)

func TestSessionsUsageRejectedBeforeEnvironmentAccess(t *testing.T) {
	// Invalid command forms reject before app construction or IPC.
	for _, args := range [][]string{nil, {"claude", "--source", "herdr"}, {"claude", "--source=managed_server"}, {"claude", "main"}, {"claude", "--dry-run"}, {"cursor"}, {"codex", "main"}, {"codex", "--dry-run"}, {"codex", "--isolated"}, {"codex", "--format", "yaml"}, {"codex", "--unknown"}} {
		code, _ := captureStdout(t, func() int { return CmdSessions(context.Background(), args) })
		if code != constants.ExitUsage {
			t.Fatalf("%v exited %d", args, code)
		}
	}
}

func TestSessionsNoSocketAndWrongOwnerNeverDial(t *testing.T) {
	for _, owner := range []bool{false, true} {
		t.Run(fmt.Sprint(owner), func(t *testing.T) {
			app := testApp(t, nil)
			if owner {
				socket, _ := wsrpctest.ServeEach(t, func(*wsrpctest.Peer) { t.Error("unowned socket contacted") })
				linkSocket(t, app, codex.Codex{}, socket)
				app.euidForTest = func() int { return os.Geteuid() + 1 }
			}
			app.dialUnix = func(context.Context, string, string) (net.Conn, error) {
				t.Fatal("dialed unavailable socket")
				return nil, nil
			}
			code, out := captureStdout(t, func() int { return runSessions(context.Background(), app, true) })
			var report sessionsReport
			if json.Unmarshal([]byte(out), &report) != nil || code != 0 || report.State != constants.SessionUnavailable || report.Sessions == nil || report.ObservedAt.IsZero() {
				t.Fatalf("invalid report %s", out)
			}
			var compact bytes.Buffer
			if err := json.Compact(&compact, []byte(out)); err != nil {
				t.Fatal(err)
			}
			const want = `{"schema_version":1,"tool":"codex","source":"managed_server","scope":"real_home_managed","state":"unavailable","observed_at":"2026-06-11T01:23:45Z","actual_auth":"unknown","truncated":false,"sessions":[]}`
			if compact.String() != want {
				t.Fatalf("frozen CLI envelope changed: %s", out)
			}
		})
	}
}

func TestSessionsRealHomeOnlyUnknownAuthAndNoPersistence(t *testing.T) {
	envVars := map[string]string{"CODEX_HOME": "/ignored/side-project"}
	app := testApp(t, envVars)
	backend := &accountOperationBackend{}
	app.backendForTest = backend
	// A broken account configuration must not prevent or attribute session metadata.
	app.Config = nil
	app.Env.LookPath = func(string) (string, error) { t.Fatal("provider lookup attempted"); return "", nil }
	app.daemonStatusQuery = func(context.Context, []string, string, ...string) (string, int) {
		t.Fatal("daemon version attempted")
		return "", 1
	}
	handler := func(p *wsrpctest.Peer) error {
		if err := p.Upgrade(); err != nil {
			return err
		}
		replies := map[int]string{1: `{"id":1,"result":{}}`, 2: `{"id":2,"result":{"data":["main","side"]}}`, 3: `{"id":3,"result":{"thread":{"id":"main","status":{"type":"active","activeFlags":[]},"cwd":"/code/side-project","preview":"CONTENT-CANARY","name":"CONTENT-CANARY"}}}`, 4: `{"id":4,"result":{"thread":{"id":"side","parentThreadId":"main","status":{"type":"idle"},"turns":[{"text":"CONTENT-CANARY"}]}}}`}
		for {
			f, err := p.ReadFrame()
			if err != nil {
				return err
			}
			if f.Op == wsrpctest.OpClose {
				return nil
			}
			var req struct {
				ID     int    `json:"id"`
				Method string `json:"method"`
			}
			if json.Unmarshal(f.Payload, &req) != nil {
				return fmt.Errorf("invalid request")
			}
			switch req.Method {
			case "initialize", "initialized", "thread/loaded/list", "thread/read":
			default:
				return fmt.Errorf("forbidden method")
			}
			if reply := replies[req.ID]; reply != "" {
				if err := p.Send(wsrpctest.Text(reply)); err != nil {
					return err
				}
			}
		}
	}
	done := make(chan error, 2)
	socket, _ := wsrpctest.ServeEach(t, func(p *wsrpctest.Peer) { done <- handler(p) })
	env := adapter.Env{Home: app.Env.Home, Getenv: func(string) string { return "" }}
	declared := (codex.Codex{}).ResidentDaemon(env).Socket
	if err := os.MkdirAll(filepath.Dir(declared), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(socket, declared); err != nil {
		t.Fatal(err)
	}
	calls := 0
	app.dialUnix = func(ctx context.Context, network, address string) (net.Conn, error) {
		calls++
		resolved, _ := filepath.EvalSymlinks(socket)
		if address != resolved {
			t.Fatal("wrong socket scope")
		}
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}
	code, out := captureStdout(t, func() int { return runSessions(context.Background(), app, true) })
	if code != 0 || strings.Contains(out, "CONTENT-CANARY") || strings.Contains(out, "parent_thread_id") {
		t.Fatalf("unsafe output: %s", out)
	}
	var report sessionsReport
	if json.Unmarshal([]byte(out), &report) != nil || report.State != constants.SessionAvailable || report.ActualAuth != constants.SessionUnknown || len(report.Sessions) != 2 || calls != 1 || len(backend.ops) != 0 {
		t.Fatalf("unexpected report: %s", out)
	}
	_, human := captureStdout(t, func() int { printSessions(report); return 0 })
	if strings.Contains(human, "CONTENT-CANARY") || !strings.Contains(human, "/code/side-project") {
		t.Fatal("unsafe human projection")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("peer did not finish")
	}
	files := []string{}
	if err := filepath.WalkDir(app.Env.Home, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			files = append(files, path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0] != declared {
		t.Fatalf("metadata persisted: %v", files)
	}
	// Changing a selected account does not enter the source of authentication.
	app.Config = testApp(t, nil).Config
	app.Config.DefaultProfile = "side"
	envVars[constants.SessionsParentThreadIDEnv] = "true"
	nextCode, nextOut := captureStdout(t, func() int { return runSessions(context.Background(), app, true) })
	if nextCode != 0 || nextOut != out || calls != 2 || len(backend.ops) != 0 {
		t.Fatal("selection altered session observation or accessed credentials")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("peer did not finish")
	}
	envVars[constants.SessionsParentThreadIDEnv] = "1"
	for _, jsonOutput := range []bool{true, false} {
		code, observed := captureStdout(t, func() int { return runSessions(context.Background(), app, jsonOutput) })
		if code != 0 || strings.Contains(observed, "CONTENT-CANARY") ||
			strings.Contains(observed, `"parent_thread_id"`) != jsonOutput {
			t.Fatalf("unexpected opted-in output: %s", observed)
		}
		if jsonOutput {
			var optedIn sessionsReport
			if json.Unmarshal([]byte(observed), &optedIn) != nil || len(optedIn.Sessions) != 2 || optedIn.Sessions[1].ParentThreadID != "main" {
				t.Fatalf("missing parent pointer: %s", observed)
			}
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("peer did not finish")
		}
	}
	if calls != 4 || len(backend.ops) != 0 {
		t.Fatal("opt-in changed connection count or accessed credentials")
	}
}

func TestSessionsHumanEnglishAndJapanese(t *testing.T) {
	report := buildSessionsReport(codex.EmptySessions(time.Date(2026, 1, 1, 0, 0, 0, 123, time.UTC)))
	report.State = constants.SessionPartial
	report.Truncated = true
	report.Sessions = []codexSessionRow{{
		Session:  codex.Session{ThreadID: "main", SessionID: "root-session", Status: constants.SessionActive, ActiveFlags: []string{constants.SessionWaitingApproval, constants.SessionWaitingInput}, CWD: "/code/side-project"},
		Adoption: &sessionadoption.Row{State: constants.AdoptionNotAdopted},
	}}
	report.Adoption = &adoptionSummary{Account: "side", SwitchedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), State: constants.AdoptionNotAdopted}
	for _, tc := range []struct {
		language string
		want     []string
	}{
		{"en", []string{"real-home managed server", "2026-01-01T00:00:00.000000123Z", "actual login: unknown", "main: session active", "session ID: root-session", "waiting for approval", "waiting for user input", "/code/side-project", "truncated", "new login: not used; restart the daemon or resume the conversation", "new login side since the switch at 2026-01-01T00:00:00Z: a conversation still uses the previous login"}},
		{"ja", []string{"実ホームの管理サーバー", "2026-01-01T00:00:00.000000123Z", "実際のログイン: 不明", "main: 処理中", "セッションID: root-session", "承認待ち", "入力待ち", "/code/side-project", "上限", "新しいログイン: 前のログインのまま", "2026-01-01T00:00:00Z の切替後の新しいログイン side: 前のログインのままの会話があります"}},
	} {
		t.Run(tc.language, func(t *testing.T) {
			if tc.language == "ja" {
				l10ntest.UseJapanese(t)
			}
			_, out := captureStdout(t, func() int { printSessions(report); return 0 })
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Fatalf("missing %q: %s", want, out)
				}
			}
		})
	}
}

func TestSessionsCommonFlagsRemainCompatible(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	configPath := filepath.Join(home, "missing-config.toml")
	for _, flags := range [][]string{{"--format", "json", "--config", configPath, "--yes", "--no-color"}, {"--json", "--config=" + configPath, "--yes=false"}} {
		code, out := captureStdout(t, func() int { return CmdSessions(context.Background(), append([]string{"codex"}, flags...)) })
		var report sessionsReport
		if code != 0 || json.Unmarshal([]byte(out), &report) != nil || report.State != constants.SessionUnavailable || report.ActualAuth != constants.SessionUnknown {
			t.Fatalf("common flags failed: %s", out)
		}
	}
}
